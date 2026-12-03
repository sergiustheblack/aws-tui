package template

import "testing"

// Init must not depend on the working directory (tests run in the package dir).
func TestInitEmbedded(t *testing.T) {
	Init()
	if tmpl.Lookup(X509Certificate) == nil {
		t.Fatalf("template %q not loaded", X509Certificate)
	}
}
