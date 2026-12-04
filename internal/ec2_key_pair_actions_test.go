package internal

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gdamore/tcell/v2"
)

const (
	testPrivateKey = "-----BEGIN OPENSSH PRIVATE KEY-----\nsecret\n-----END OPENSSH PRIVATE KEY-----"
	testKeyPairXML = `<item><keyPairId>key-1</keyPairId><keyName>deploy</keyName><keyType>ed25519</keyType></item>`
)

func TestEC2KeyPairsReadOnlyHasNoWriteActions(t *testing.T) {
	r := newFakeEC2Repo(t, false, &fakeEC2{})
	if got := actionNames(NewEC2KeyPairs(r, &Application{}).GetKeyActions()); len(got) != 2 {
		t.Errorf("expected only Public Key and Tags in read-only mode, got %v", got)
	}
}

func TestEC2KeyPairCreate(t *testing.T) {
	fake := &fakeEC2{keyPairs: testKeyPairXML}
	r := newFakeEC2Repo(t, true, fake)
	a, screen := newTestApplication(t, nil)
	v := NewEC2KeyPairs(r, a)
	a.app.QueueUpdate(func() { addComponent(t, a, v) })
	sync(t, a)

	path := filepath.Join(t.TempDir(), "keys", "new.pem")
	// Name > Type > Format > Save to (replaced) > Create, then confirm
	typeKeys(t, a, screen, "n")
	if name := frontPage(a); name != "form" {
		t.Fatalf("expected create form, got page %q", name)
	}
	typeKeys(t, a, screen, "new", tcell.KeyTab, tcell.KeyTab, tcell.KeyTab, tcell.KeyCtrlU, path, tcell.KeyTab, tcell.KeyEnter)
	if name := frontPage(a); name != "confirm" {
		t.Fatalf("expected confirmation, got page %q", name)
	}
	typeKeys(t, a, screen, tcell.KeyTab, tcell.KeyEnter)
	got := fake.getCalls()
	if len(got) != 1 || got[0].Get("Action") != "CreateKeyPair" || got[0].Get("KeyName") != "new" ||
		got[0].Get("KeyType") != "rsa" || got[0].Get("KeyFormat") != "pem" {
		t.Fatalf("expected CreateKeyPair of an RSA .pem key named new, got %v", got)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != testPrivateKey {
		t.Fatalf("expected the private key in %v, got %q, %v", path, data, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("expected mode 0600, got %v", info.Mode().Perm())
	}
	if name := frontPage(a); name != "message" {
		t.Errorf("expected a message saying where the key is, got page %q", name)
	}
}

func TestEC2KeyPairCreateDoesNotOverwrite(t *testing.T) {
	fake := &fakeEC2{}
	r := newFakeEC2Repo(t, true, fake)
	a, _ := newTestApplication(t, nil)
	path := filepath.Join(t.TempDir(), "existing.pem")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.createKeyPair(r, "k", keyTypes[0], keyFormats[0], path); err == nil {
		t.Fatal("expected an error for an existing file")
	}
	if got := fake.getCalls(); len(got) != 0 {
		t.Errorf("expected no key pair to be created, got %v", got)
	}
	if data, _ := os.ReadFile(path); string(data) != "old" {
		t.Errorf("existing file was changed: %q", data)
	}
}

func TestEC2KeyPairDefaultFile(t *testing.T) {
	if got := defaultKeyFile("a/b", "ppk"); got != "~/.ssh/a_b.ppk" {
		t.Errorf("got %q", got)
	}
}

func TestEC2KeyPairImport(t *testing.T) {
	fake := &fakeEC2{keyPairs: testKeyPairXML}
	r := newFakeEC2Repo(t, true, fake)
	a, screen := newTestApplication(t, nil)
	v := NewEC2KeyPairs(r, a)
	a.app.QueueUpdate(func() { addComponent(t, a, v) })
	sync(t, a)

	path := filepath.Join(t.TempDir(), "id.pub")
	if err := os.WriteFile(path, []byte("ssh-ed25519 AAAAC3 me@host\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	typeKeys(t, a, screen, "i", "laptop", tcell.KeyTab, tcell.KeyCtrlU, path, tcell.KeyTab, tcell.KeyEnter)
	if name := frontPage(a); name != "confirm" {
		t.Fatalf("expected confirmation, got page %q", name)
	}
	typeKeys(t, a, screen, tcell.KeyTab, tcell.KeyEnter)
	got := fake.getCalls()
	// the SDK base64-encodes the key
	if len(got) != 1 || got[0].Get("Action") != "ImportKeyPair" || got[0].Get("KeyName") != "laptop" ||
		got[0].Get("PublicKeyMaterial") != "c3NoLWVkMjU1MTkgQUFBQUMzIG1lQGhvc3Q=" {
		t.Fatalf("expected ImportKeyPair of laptop, got %v", got)
	}
}

func TestReadPublicKey(t *testing.T) {
	key, err := readPublicKey("  ssh-rsa AAAA x ")
	if err != nil || string(key) != "ssh-rsa AAAA x" {
		t.Errorf("expected the key itself, got %q, %v", key, err)
	}
	if _, err := readPublicKey(filepath.Join(t.TempDir(), "missing.pub")); err == nil {
		t.Error("expected an error for a missing file")
	}
	if got := summarizePublicKey([]byte("ssh-ed25519 AAAA me@host")); got != "ssh-ed25519 me@host" {
		t.Errorf("got %q", got)
	}
}

func TestEC2KeyPairDelete(t *testing.T) {
	fake := &fakeEC2{keyPairs: testKeyPairXML}
	r := newFakeEC2Repo(t, true, fake)
	a, screen := newTestApplication(t, nil)
	v := NewEC2KeyPairs(r, a)
	a.app.QueueUpdate(func() { addComponent(t, a, v) })
	sync(t, a)

	typeKeys(t, a, screen, "D")
	if name := frontPage(a); name != "confirm" {
		t.Fatalf("expected confirmation, got page %q", name)
	}
	typeKeys(t, a, screen, tcell.KeyTab, tcell.KeyEnter)
	got := fake.getCalls()
	if len(got) != 1 || got[0].Get("Action") != "DeleteKeyPair" || got[0].Get("KeyPairId") != "key-1" {
		t.Fatalf("expected DeleteKeyPair of key-1, got %v", got)
	}
	item, err := v.Selected()
	if err != nil || describeKeyPair(item) != "deploy (key-1)" {
		t.Errorf("unexpected description %q, %v", describeKeyPair(item), err)
	}
}
