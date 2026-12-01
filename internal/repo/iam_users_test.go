package repo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
)

// newTestIAM returns an IAM repo talking to a local server that answers
// actions from responses (the inner XML of the result element) and records
// the requests it gets. Actions not in responses get an empty result. It
// never reaches AWS.
func newTestIAM(t *testing.T, allowWrite bool, responses map[string]string) (*IAM, *[]url.Values) {
	t.Helper()
	var requests []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		params, _ := url.ParseQuery(string(body))
		requests = append(requests, params)
		action := params.Get("Action")
		w.Header().Set("Content-Type", "text/xml")
		if action == "GetLoginProfile" && responses[action] == "" {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `<ErrorResponse><Error><Type>Sender</Type><Code>NoSuchEntity</Code><Message>not found</Message></Error></ErrorResponse>`)
			return
		}
		io.WriteString(w, `<`+action+`Response xmlns="https://iam.amazonaws.com/doc/2010-05-08/"><`+action+`Result>`+responses[action]+`</`+action+`Result></`+action+`Response>`)
	}))
	t.Cleanup(srv.Close)
	client := iam.New(iam.Options{
		Region:           "us-east-1",
		BaseEndpoint:     aws.String(srv.URL),
		Credentials:      aws.AnonymousCredentials{},
		RetryMaxAttempts: 1,
	})
	return NewIAM(client, allowWrite), &requests
}

func TestIAMWritesNeedAllowWrite(t *testing.T) {
	r, requests := newTestIAM(t, false, nil)
	ctx := context.Background()
	calls := map[string]func() error{
		"set password":  func() error { return r.SetPassword(ctx, "u", "pw", true, false) },
		"require reset": func() error { return r.SetPasswordResetRequired(ctx, "u", true) },
		"disable":       func() error { return r.DisableConsoleAccess(ctx, "u") },
		"delete":        func() error { return r.DeleteUser(ctx, IAMUserDependencies{UserName: "u"}) },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrReadOnly) {
			t.Errorf("%v: expected ErrReadOnly, got %v", name, err)
		}
	}
	if len(*requests) != 0 {
		t.Errorf("expected no requests, got %v", *requests)
	}
}

func TestIAMGetLoginProfileMissing(t *testing.T) {
	r, _ := newTestIAM(t, false, nil)
	profile, err := r.GetLoginProfile(context.Background(), "u")
	if err != nil || profile != nil {
		t.Errorf("expected no profile and no error, got %v, %v", profile, err)
	}
}

func TestIAMSetPassword(t *testing.T) {
	r, requests := newTestIAM(t, true, nil)
	ctx := context.Background()
	if err := r.SetPassword(ctx, "u", "pw1", true, false); err != nil {
		t.Fatal(err)
	}
	if err := r.SetPassword(ctx, "u", "pw2", false, true); err != nil {
		t.Fatal(err)
	}
	got := *requests
	if len(got) != 2 {
		t.Fatalf("expected two requests, got %v", got)
	}
	if got[0].Get("Action") != "CreateLoginProfile" || got[0].Get("Password") != "pw1" || got[0].Get("PasswordResetRequired") != "true" {
		t.Errorf("expected CreateLoginProfile, got %v", got[0])
	}
	if got[1].Get("Action") != "UpdateLoginProfile" || got[1].Get("Password") != "pw2" || got[1].Get("PasswordResetRequired") != "false" {
		t.Errorf("expected UpdateLoginProfile, got %v", got[1])
	}
}

func TestIAMDeleteUserRemovesDependencies(t *testing.T) {
	r, requests := newTestIAM(t, true, map[string]string{
		"GetLoginProfile":          `<LoginProfile><UserName>u</UserName><CreateDate>2026-01-01T00:00:00Z</CreateDate></LoginProfile>`,
		"ListAccessKeys":           `<AccessKeyMetadata><member><AccessKeyId>AK1</AccessKeyId></member></AccessKeyMetadata>`,
		"ListSigningCertificates":  `<Certificates><member><CertificateId>C1</CertificateId><UserName>u</UserName><CertificateBody>x</CertificateBody><Status>Active</Status></member></Certificates>`,
		"ListSSHPublicKeys":        `<SSHPublicKeys><member><SSHPublicKeyId>S1</SSHPublicKeyId><UserName>u</UserName><Status>Active</Status><UploadDate>2026-01-01T00:00:00Z</UploadDate></member></SSHPublicKeys>`,
		"ListMFADevices":           `<MFADevices><member><SerialNumber>arn:aws:iam::1:mfa/u</SerialNumber><UserName>u</UserName><EnableDate>2026-01-01T00:00:00Z</EnableDate></member><member><SerialNumber>GAHT1</SerialNumber><UserName>u</UserName><EnableDate>2026-01-01T00:00:00Z</EnableDate></member></MFADevices>`,
		"ListUserPolicies":         `<PolicyNames><member>inline1</member></PolicyNames>`,
		"ListAttachedUserPolicies": `<AttachedPolicies><member><PolicyArn>arn:aws:iam::aws:policy/ReadOnlyAccess</PolicyArn></member></AttachedPolicies>`,
		"ListGroupsForUser":        `<Groups><member><GroupName>devs</GroupName><GroupId>G</GroupId><Arn>a</Arn><Path>/</Path><CreateDate>2026-01-01T00:00:00Z</CreateDate></member></Groups>`,
	})
	ctx := context.Background()
	d, err := r.GetUserDependencies(ctx, "u")
	if err != nil {
		t.Fatal(err)
	}
	*requests = nil
	if err := r.DeleteUser(ctx, d); err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, req := range *requests {
		if req.Get("UserName") != "u" && req.Get("Action") != "DeleteVirtualMFADevice" {
			t.Errorf("request for another user: %v", req)
		}
		actions = append(actions, req.Get("Action"))
	}
	want := []string{
		"DeleteLoginProfile", "DeleteAccessKey", "DeleteSigningCertificate", "DeleteSSHPublicKey",
		"DeactivateMFADevice", "DeleteVirtualMFADevice", "DeactivateMFADevice", // the hardware token is only deactivated
		"DeleteUserPolicy", "DetachUserPolicy", "RemoveUserFromGroup", "DeleteUser",
	}
	if !slices.Equal(actions, want) {
		t.Errorf("expected %v, got %v", want, actions)
	}
	if lines := d.Describe(); !slices.Contains(lines, "attached policy ReadOnlyAccess") || len(lines) != 9 {
		t.Errorf("unexpected description %v", lines)
	}
}
