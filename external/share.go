package external

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/IceWhaleTech/CasaOS-Common/internalapi"
)

const (
	APICasaOSShare              = "/v1/samba/shares"
	APICasaOSShareDeleteByMount = "/v1/internal/samba/shares/delete-by-mount"
)

type ShareService interface {
	DeleteShare(id string) error
	// DeleteShareByMountPoint is a single, non-retried request: a lost response leaves the outcome unknown.
	DeleteShareByMountPoint(mountPoint string) error
}
type shareService struct {
	client *http.Client
}

func (n *shareService) DeleteShare(id string) error {
	response, err := privateRequest(n.client, http.MethodDelete, APICasaOSShare+"/"+id, []byte("{}"))
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return errors.New("failed to send share (status code: " + fmt.Sprint(response.StatusCode) + ")")
	}
	return nil
}

func (n *shareService) DeleteShareByMountPoint(mountPoint string) error {
	// Mirrors the server's validation so bad input never reaches the socket.
	if mountPoint == "" || mountPoint == "/" || len(mountPoint) > 4096 || !filepath.IsAbs(mountPoint) ||
		filepath.Clean(mountPoint) != mountPoint || strings.ContainsRune(mountPoint, 0) {
		return errors.New("invalid mount point")
	}
	body, err := json.Marshal(map[string]string{"mount_point": mountPoint})
	if err != nil {
		return err
	}
	// Copy so DeleteShare keeps default redirect handling; a mutation must not follow redirects.
	client := *n.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := privateRequest(&client, http.MethodPost, APICasaOSShareDeleteByMount, body)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusOK {
		return nil
	}
	var msg struct {
		Message string `json:"message"`
	}
	// Bounded read; a truncated or non-JSON body simply yields no message.
	_ = json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&msg)
	if msg.Message != "" {
		return fmt.Errorf("failed to delete share by mount point (status code: %d): %q", response.StatusCode, msg.Message)
	}
	return fmt.Errorf("failed to delete share by mount point (status code: %d)", response.StatusCode)
}

func NewShareService(runtimePath string) ShareService {
	return &shareService{
		client: internalapi.NewClient(runtimePath, internalapi.CasaOSSocket, 30*time.Second),
	}
}
