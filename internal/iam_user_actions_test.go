package internal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	stdsync "sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/bporter816/aws-tui/internal/repo"
	"github.com/gdamore/tcell/v2"
)

// fakeIAM is a local IAM endpoint with one user, u, that has an access key
// and, if loginProfile is set, console access. It records the requests that
// change something. It never reaches AWS.
type fakeIAM struct {
	loginProfile bool
	mu           stdsync.Mutex
	calls        []url.Values
}

func (f *fakeIAM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	params, _ := url.ParseQuery(string(body))
	action := params.Get("Action")
	w.Header().Set("Content-Type", "text/xml")
	var result string
	switch {
	case action == "ListUsers":
		result = `<Users><member><UserName>u</UserName><UserId>AIDAU</UserId><Arn>arn:aws:iam::1:user/u</Arn><Path>/</Path><CreateDate>2026-01-01T00:00:00Z</CreateDate></member></Users>`
	case action == "GetLoginProfile":
		if !f.loginProfile {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `<ErrorResponse><Error><Type>Sender</Type><Code>NoSuchEntity</Code><Message>not found</Message></Error></ErrorResponse>`)
			return
		}
		result = `<LoginProfile><UserName>u</UserName><CreateDate>2026-01-01T00:00:00Z</CreateDate></LoginProfile>`
	case action == "ListAccessKeys":
		result = `<AccessKeyMetadata><member><AccessKeyId>AK1</AccessKeyId></member></AccessKeyMetadata>`
	case strings.HasPrefix(action, "List"):
	default:
		f.mu.Lock()
		f.calls = append(f.calls, params)
		f.mu.Unlock()
	}
	io.WriteString(w, `<`+action+`Response xmlns="https://iam.amazonaws.com/doc/2010-05-08/"><`+action+`Result>`+result+`</`+action+`Result></`+action+`Response>`)
}

func (f *fakeIAM) getCalls() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.calls...)
}

func newFakeIAMRepo(t *testing.T, allowWrite bool, fake *fakeIAM) *repo.IAM {
	t.Helper()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	client := iam.New(iam.Options{
		Region:           "us-east-1",
		BaseEndpoint:     aws.String(srv.URL),
		Credentials:      aws.AnonymousCredentials{},
		RetryMaxAttempts: 1,
	})
	return repo.NewIAM(client, allowWrite)
}

func TestIAMUsersReadOnlyHasNoWriteActions(t *testing.T) {
	r := newFakeIAMRepo(t, false, &fakeIAM{})
	got := actionNames(NewIAMUsers(r, nil, &Application{}).GetKeyActions())
	if slices.Contains(got, "Manage User") || slices.Contains(got, "Delete User") {
		t.Errorf("expected no write actions in read-only mode, got %v", got)
	}
}

func TestIAMUserEnableConsoleAccess(t *testing.T) {
	fake := &fakeIAM{}
	r := newFakeIAMRepo(t, true, fake)
	a, screen := newTestApplication(t, nil)
	v := NewIAMUsers(r, nil, a)
	a.app.QueueUpdate(func() { addComponent(t, a, v) })
	sync(t, a)

	typeKeys(t, a, screen, "m")
	if name := frontPage(a); name != "menu" {
		t.Fatalf("expected action menu, got page %q", name)
	}
	// without console access the menu offers to enable it, not to disable it
	typeKeys(t, a, screen, "c")
	if name := frontPage(a); name != "menu" {
		t.Fatalf("expected c to do nothing without console access, got page %q", name)
	}
	typeKeys(t, a, screen, "p")
	if name := frontPage(a); name != "form" {
		t.Fatalf("expected password form, got page %q", name)
	}
	// Password > Confirm > reset checkbox (unchecked) > Save, then confirm
	typeKeys(t, a, screen, "Secret-1", tcell.KeyTab, "Secret-1", tcell.KeyTab, " ", tcell.KeyTab, tcell.KeyEnter)
	if name := frontPage(a); name != "confirm" {
		t.Fatalf("expected confirmation, got page %q", name)
	}
	typeKeys(t, a, screen, tcell.KeyTab, tcell.KeyEnter)
	got := fake.getCalls()
	if len(got) != 1 || got[0].Get("Action") != "CreateLoginProfile" || got[0].Get("UserName") != "u" ||
		got[0].Get("Password") != "Secret-1" || got[0].Get("PasswordResetRequired") == "true" {
		t.Fatalf("expected CreateLoginProfile for u, got %v", got)
	}
	if name := frontPage(a); name == "form" || name == "confirm" || name == "message" {
		t.Errorf("expected the form to be closed, got page %q", name)
	}
}

func TestIAMUserPasswordMismatch(t *testing.T) {
	fake := &fakeIAM{loginProfile: true}
	r := newFakeIAMRepo(t, true, fake)
	a, screen := newTestApplication(t, nil)
	v := NewIAMUsers(r, nil, a)
	a.app.QueueUpdate(func() { addComponent(t, a, v) })
	sync(t, a)

	typeKeys(t, a, screen, "m", "p", "one", tcell.KeyTab, "two", tcell.KeyTab, tcell.KeyTab, tcell.KeyEnter)
	if name := frontPage(a); name != "error" {
		t.Fatalf("expected an error, got page %q", name)
	}
	if got := fake.getCalls(); len(got) != 0 {
		t.Errorf("expected no calls, got %v", got)
	}
}

func TestIAMUserDelete(t *testing.T) {
	fake := &fakeIAM{loginProfile: true}
	r := newFakeIAMRepo(t, true, fake)
	a, screen := newTestApplication(t, nil)
	v := NewIAMUsers(r, nil, a)
	a.app.QueueUpdate(func() { addComponent(t, a, v) })
	sync(t, a)

	typeKeys(t, a, screen, "D")
	if name := frontPage(a); name != "confirm" {
		t.Fatalf("expected confirmation, got page %q", name)
	}
	typeKeys(t, a, screen, tcell.KeyEnter) // Cancel is the default button
	if got := fake.getCalls(); len(got) != 0 {
		t.Fatalf("expected no calls after cancel, got %v", got)
	}
	typeKeys(t, a, screen, "D", tcell.KeyTab, tcell.KeyEnter)
	var actions []string
	for _, c := range fake.getCalls() {
		actions = append(actions, c.Get("Action"))
	}
	if want := []string{"DeleteLoginProfile", "DeleteAccessKey", "DeleteUser"}; !slices.Equal(actions, want) {
		t.Errorf("expected %v, got %v", want, actions)
	}
}

func TestDeleteUserTextLimitsList(t *testing.T) {
	d := repo.IAMUserDependencies{UserName: "u"}
	for range maxListedDependencies + 3 {
		d.AccessKeys = append(d.AccessKeys, "AK")
	}
	text := deleteUserText(d)
	if !strings.Contains(text, "…and 3 more") || !strings.Contains(text, "cannot be undone") {
		t.Errorf("unexpected text %q", text)
	}
}

func TestGeneratePassword(t *testing.T) {
	for range 50 {
		pw, err := generatePassword()
		if err != nil {
			t.Fatal(err)
		}
		if len(pw) != passwordLength {
			t.Fatalf("expected %v chars, got %q", passwordLength, pw)
		}
		for _, set := range []string{passwordLower, passwordUpper, passwordDigits, passwordSymbols} {
			if !strings.ContainsAny(pw, set) {
				t.Fatalf("expected one of %q in %q", set, pw)
			}
		}
	}
}
