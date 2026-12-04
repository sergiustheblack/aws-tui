package repo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2Types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// newTestEC2 returns an EC2 repo talking to a local server that records the
// query parameters of the requests it gets. It never reaches AWS.
func newTestEC2(t *testing.T, allowWrite bool) (*EC2, *[]url.Values) {
	t.Helper()
	var requests []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		params, _ := url.ParseQuery(string(body))
		requests = append(requests, params)
		w.Header().Set("Content-Type", "text/xml")
		io.WriteString(w, `<Response xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>1</requestId></Response>`)
	}))
	t.Cleanup(srv.Close)
	client := ec2.New(ec2.Options{
		Region:           "us-east-1",
		BaseEndpoint:     aws.String(srv.URL),
		Credentials:      aws.AnonymousCredentials{},
		RetryMaxAttempts: 1,
	})
	return NewEC2(client, allowWrite), &requests
}

// ec2WriteCalls calls every EC2 method that changes resources.
var ec2WriteCalls = []struct {
	name   string
	call   func(*EC2) error
	params map[string]string
}{
	{"start", func(e *EC2) error { return e.StartInstance(context.Background(), "i-1") },
		map[string]string{"Action": "StartInstances", "InstanceId.1": "i-1"}},
	{"stop", func(e *EC2) error { return e.StopInstance(context.Background(), "i-1", false, false) },
		map[string]string{"Action": "StopInstances", "InstanceId.1": "i-1", "Force": "false", "Hibernate": "false"}},
	{"force stop", func(e *EC2) error { return e.StopInstance(context.Background(), "i-1", true, false) },
		map[string]string{"Action": "StopInstances", "InstanceId.1": "i-1", "Force": "true"}},
	{"hibernate", func(e *EC2) error { return e.StopInstance(context.Background(), "i-1", false, true) },
		map[string]string{"Action": "StopInstances", "InstanceId.1": "i-1", "Hibernate": "true"}},
	{"reboot", func(e *EC2) error { return e.RebootInstance(context.Background(), "i-1") },
		map[string]string{"Action": "RebootInstances", "InstanceId.1": "i-1"}},
	{"terminate", func(e *EC2) error { return e.TerminateInstance(context.Background(), "i-1") },
		map[string]string{"Action": "TerminateInstances", "InstanceId.1": "i-1"}},
	{"attach", func(e *EC2) error { return e.AttachVolume(context.Background(), "vol-1", "i-1", "/dev/sdf") },
		map[string]string{"Action": "AttachVolume", "VolumeId": "vol-1", "InstanceId": "i-1", "Device": "/dev/sdf"}},
	{"detach", func(e *EC2) error { return e.DetachVolume(context.Background(), "vol-1", "i-1", true) },
		map[string]string{"Action": "DetachVolume", "VolumeId": "vol-1", "InstanceId": "i-1", "Force": "true"}},
	{"delete", func(e *EC2) error { return e.DeleteVolume(context.Background(), "vol-1") },
		map[string]string{"Action": "DeleteVolume", "VolumeId": "vol-1"}},
	{"create key pair", func(e *EC2) error {
		_, err := e.CreateKeyPair(context.Background(), "k", ec2Types.KeyTypeEd25519, ec2Types.KeyFormatPem)
		return err
	}, map[string]string{"Action": "CreateKeyPair", "KeyName": "k", "KeyType": "ed25519", "KeyFormat": "pem"}},
	{"import key pair", func(e *EC2) error { return e.ImportKeyPair(context.Background(), "k", []byte("ssh-ed25519 AAAA")) },
		map[string]string{"Action": "ImportKeyPair", "KeyName": "k", "PublicKeyMaterial": "c3NoLWVkMjU1MTkgQUFBQQ=="}},
	{"delete key pair", func(e *EC2) error { return e.DeleteKeyPair(context.Background(), "key-1") },
		map[string]string{"Action": "DeleteKeyPair", "KeyPairId": "key-1"}},
}

func TestEC2WriteReadOnly(t *testing.T) {
	for _, test := range ec2WriteCalls {
		e, requests := newTestEC2(t, false)
		if err := test.call(e); !errors.Is(err, ErrReadOnly) {
			t.Errorf("%v: expected ErrReadOnly, got %v", test.name, err)
		}
		if len(*requests) != 0 {
			t.Errorf("%v: expected no requests in read-only mode, got %v", test.name, *requests)
		}
	}
}

func TestEC2Write(t *testing.T) {
	for _, test := range ec2WriteCalls {
		e, requests := newTestEC2(t, true)
		if err := test.call(e); err != nil {
			t.Errorf("%v: %v", test.name, err)
			continue
		}
		if len(*requests) != 1 {
			t.Errorf("%v: expected one request, got %v", test.name, *requests)
			continue
		}
		for k, want := range test.params {
			if got := (*requests)[0].Get(k); got != want {
				t.Errorf("%v: expected %v=%v, got %q in %v", test.name, k, want, got, (*requests)[0])
			}
		}
	}
}
