package setup

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestVerifySHA256(t *testing.T) {
	data := []byte("binary")
	h := sha256.Sum256(data)
	sums := hex.EncodeToString(h[:]) + "  tool.zip\nabc  other.zip\n"
	if err := VerifySHA256(data, sums, "tool.zip"); err != nil {
		t.Fatal(err)
	}
	if err := VerifySHA256([]byte("tampered"), sums, "tool.zip"); err == nil {
		t.Error("tampered data must fail")
	}
	if err := VerifySHA256(data, sums, "missing.zip"); err == nil {
		t.Error("unlisted file must fail")
	}
}

func TestPlanPrefersBrewThenVerifiedDownload(t *testing.T) {
	a := Plan([]string{"terraformer", "aztfexport", "az"}, true, "darwin")
	for _, x := range a {
		if x.Method != Brew {
			t.Errorf("%s should use brew, got %s", x.Tool, x.Method)
		}
	}
	b := Plan([]string{"terraformer", "aztfexport", "az"}, false, "linux")
	got := map[string]Action{}
	for _, x := range b {
		got[x.Tool] = x
	}
	if got["aztfexport"].Method != Download || got["aztfexport"].Unverified {
		t.Error("aztfexport download must be checksum-verified")
	}
	if got["terraformer"].Method != Download || !got["terraformer"].Unverified {
		t.Error("terraformer download must be flagged unverified")
	}
	if got["az"].Method != Manual {
		t.Error("cloud CLIs are manual without brew")
	}
	if w := Plan([]string{"terraform"}, true, "windows"); w[0].Method != Manual {
		t.Error("windows is manual")
	}
}
