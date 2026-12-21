package external

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/IceWhaleTech/CasaOS-Common/internalapi"
)

const (
	CasaOSURLFilename = "casaos.url"
	APICasaOSNotify   = "/v1/notify"
)

type NotifyService interface {
	SendNotify(path string, message interface{}) error
	SendSystemStatusNotify(message map[string]interface{}) error
}
type notifyService struct {
	client *http.Client
}

func (n *notifyService) SendNotify(path string, message interface{}) error {
	body, err := json.Marshal(message)
	if err != nil {
		return err
	}

	response, err := privateRequest(n.client, http.MethodPost, APICasaOSNotify+"/"+path, body)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return errors.New("failed to send notify (status code: " + fmt.Sprint(response.StatusCode) + ")")
	}

	return nil
}

// disk: "sys_disk":{"size":56866869248,"avail":5855485952,"health":true,"used":48099700736}
// usb:   "sys_usb":[{"name": "sdc","size": 7747397632,"model": "DataTraveler_2.0","avail": 7714418688,"children": null}]
func (n *notifyService) SendSystemStatusNotify(message map[string]interface{}) error {
	return n.SendNotify("system_status", message)
}

func NewNotifyService(runtimePath string) NotifyService {
	return &notifyService{
		client: internalapi.NewClient(runtimePath, internalapi.CasaOSSocket, 5*time.Second),
	}
}
