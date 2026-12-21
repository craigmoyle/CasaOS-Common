// The external package provides functions for interacting with CasaOS services.
package external

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/IceWhaleTech/CasaOS-Common/internalapi"
	"github.com/IceWhaleTech/CasaOS-Common/model"
)

const (
	ManagementURLFilename = "management.url"
	StaticURLFilename     = "static.url"
	APIGatewayRoutes      = "/v1/gateway/routes"
	APIGatewayPort        = "/v1/gateway/port"
)

type ManagementService interface {
	CreateRoute(route *model.Route) error
	ChangePort(request *model.ChangePortRequest) error
	GetPort() (error, string)
}

type managementService struct{ client *http.Client }

func privateRequest(client *http.Client, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequest(method, "http://unix"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete {
		req.Header.Set("Content-Type", "application/json")
	}
	if method == http.MethodPut {
		req.Header.Set("accept", "application/json")
	}
	return client.Do(req)
}

func (m *managementService) CreateRoute(route *model.Route) error {
	body, err := json.Marshal(route)
	if err != nil {
		return err
	}
	response, err := privateRequest(m.client, http.MethodPost, APIGatewayRoutes, body)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		return errors.New("failed to create route (status code: " + fmt.Sprint(response.StatusCode) + ")")
	}
	return nil
}

func (m *managementService) ChangePort(request *model.ChangePortRequest) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	response, err := privateRequest(m.client, http.MethodPut, APIGatewayPort, body)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("failed to change port (status code: " + fmt.Sprint(response.StatusCode) + ")")
	}
	return nil
}

func (m *managementService) GetPort() (error, string) {
	response, err := privateRequest(m.client, http.MethodGet, APIGatewayPort, nil)
	if err != nil {
		return err, ""
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New("failed to change port (status code: " + fmt.Sprint(response.StatusCode) + ")"), ""
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return err, ""
	}
	return nil, string(body)
}

func NewManagementService(runtimePath string) (ManagementService, error) {
	client := internalapi.NewClient(runtimePath, internalapi.GatewaySocket, 30*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/ping", nil)
		if err != nil {
			return nil, err
		}
		response, err := client.Do(req)
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return &managementService{client: client}, nil
			}
			err = fmt.Errorf("failed to ping gateway (status code: %d)", response.StatusCode)
		}
		select {
		case <-ctx.Done():
			client.CloseIdleConnections()
			return nil, fmt.Errorf("gateway not ready: %w", err)
		case <-time.After(time.Second):
		}
	}
}
