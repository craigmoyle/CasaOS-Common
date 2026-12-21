package external

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/IceWhaleTech/CasaOS-Common/internalapi"
	"github.com/IceWhaleTech/CasaOS-Common/utils/constants"
	"github.com/IceWhaleTech/CasaOS-Common/utils/jwt"
	"github.com/orca-zhang/ecache"
)

const (
	// Deprecated: nothing in this package reads this file any more. The signing key
	// and token validation use internalapi.UserServiceSocket only; a TCP address
	// file is spoofable by any local process. Kept so dependants still compile.
	UserServiceAddressFilename = "user-service.url"
	GatewaySockFilename        = "zimaos-gateway.sock"

	// maxJWKSBytes bounds the JWKS response; a real one is a few hundred bytes.
	maxJWKSBytes       = 64 << 10
	maxParseTokenBytes = 64 << 10
)

var (
	// publicKeyMu guards the two cache fields below. It is never held across the
	// network call, so a stalled user-service cannot block cached lookups.
	publicKeyMu            sync.Mutex
	cachedPublicKey        *ecdsa.PublicKey
	lastUpdate             time.Time
	jwksFetchTimeout       = 5 * time.Second
	invalidParseTokenCache = ecache.NewLRUCache(2, 16, time.Minute)
	// userServiceRuntimePath is where ParseToken finds the private user-service socket.
	userServiceRuntimePath = constants.DefaultRuntimePath
)

var (
	errTokenInvalid = errors.New("token is invalid")
	errTokenExpired = errors.New("token is expired")
)

type tokenCacheSentinel uint8

const (
	tokenCacheSentinelInvalid tokenCacheSentinel = iota + 1
	tokenCacheSentinelExpired
)

type ParsedToken struct {
	Valid     bool   `json:"valid"`
	ExpiresAt int64  `json:"expires_at"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	UserID    int    `json:"user_id"`
}

func GetPublicKey(runtimePath string) (*ecdsa.PublicKey, error) {
	publicKeyMu.Lock()
	if cachedPublicKey != nil && time.Since(lastUpdate) < 10*time.Second {
		key := cachedPublicKey
		publicKeyMu.Unlock()
		return key, nil
	}
	publicKeyMu.Unlock()

	// Private socket only: no TCP / user-service.url fallback, so a process that
	// binds a stale loopback port cannot substitute its own signing key.
	client := internalapi.NewClient(runtimePath, internalapi.UserServiceSocket, jwksFetchTimeout)
	defer client.CloseIdleConnections()
	resp, err := client.Get("http://unix/" + jwt.JWKSPath)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch JWKS: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to fetch JWKS: received status code %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJWKSBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read JWKS response: %w", err)
	}
	if len(body) > maxJWKSBytes {
		return nil, fmt.Errorf("JWKS response exceeds %d bytes", maxJWKSBytes)
	}

	var jwks jwt.JWKS
	err = json.Unmarshal(body, &jwks)
	if err != nil {
		return nil, fmt.Errorf("failed to parse JWKS: %w", err)
	}

	// Only the first key is used: UserService publishes exactly one signing key,
	// and the JWKS carries no kid for tokens to select by. Rotation to multiple
	// keys needs kid-based selection here first.
	if len(jwks.Keys) == 0 {
		return nil, fmt.Errorf("no keys found in JWKS")
	}

	key := jwks.Keys[0]
	xBytes, err := base64.RawURLEncoding.DecodeString(key.X)
	if err != nil {
		return nil, fmt.Errorf("failed to decode JWK x value: %w", err)
	}

	yBytes, err := base64.RawURLEncoding.DecodeString(key.Y)
	if err != nil {
		return nil, fmt.Errorf("failed to decode JWK y value: %w", err)
	}

	publicKey := &ecdsa.PublicKey{
		Curve: elliptic.P256(),
		X:     new(big.Int).SetBytes(xBytes),
		Y:     new(big.Int).SetBytes(yBytes),
	}

	publicKeyMu.Lock()
	cachedPublicKey = publicKey
	lastUpdate = time.Now()
	publicKeyMu.Unlock()

	return publicKey, nil
}

func ParseToken(token string) (*ParsedToken, error) {
	normalizedToken := strings.TrimSpace(token)
	if normalizedToken == "" {
		return nil, errors.New("token is empty")
	}

	cacheKey := normalizedToken

	if cachedEntry, found := invalidParseTokenCache.Get(cacheKey); found {
		switch cachedEntry.(tokenCacheSentinel) {
		case tokenCacheSentinelInvalid:
			return nil, errTokenInvalid
		case tokenCacheSentinelExpired:
			return nil, errTokenExpired
		}
	}

	requestBody, err := json.Marshal(struct {
		Token string `json:"token"`
	}{Token: normalizedToken})
	if err != nil {
		return nil, err
	}

	// Token validation also goes over the private socket only: a spoofed validator
	// could vouch for any token.
	client := internalapi.NewClient(userServiceRuntimePath, internalapi.UserServiceSocket, 30*time.Second)
	defer client.CloseIdleConnections()
	resp, err := client.Post("http://unix/v1/users/parse-token", "application/json", bytes.NewReader(requestBody))
	if err != nil {
		return nil, fmt.Errorf("failed to parse token: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUnauthorized {
			invalidParseTokenCache.Put(cacheKey, tokenCacheSentinelInvalid)
		}
		return nil, fmt.Errorf("failed to parse token: received status code %d", resp.StatusCode)
	}

	var parsedResp struct {
		Success int         `json:"success"`
		Message string      `json:"message"`
		Data    ParsedToken `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxParseTokenBytes)).Decode(&parsedResp); err != nil {
		return nil, fmt.Errorf("failed to decode parse token response: %w", err)
	}

	if !parsedResp.Data.Valid {
		invalidParseTokenCache.Put(cacheKey, tokenCacheSentinelInvalid)
		return nil, errTokenInvalid
	}

	if parsedResp.Data.isExpired() {
		invalidParseTokenCache.Put(cacheKey, tokenCacheSentinelExpired)
		return nil, errTokenExpired
	}

	return &parsedResp.Data, nil
}

func (p *ParsedToken) isExpired() bool {
	return p.ExpiresAt <= time.Now().Unix()
}
