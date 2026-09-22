package providers

import "testing"

func TestCompanyKeyNormalizes(t *testing.T) {
	if CompanyKey("Acme, Inc.") != CompanyKey("acme inc") {
		t.Fatalf("keys differ: %q vs %q", CompanyKey("Acme, Inc."), CompanyKey("acme inc"))
	}
	if CompanyKey("  ") != "" {
		t.Fatalf("blank key: %q", CompanyKey("  "))
	}
}
