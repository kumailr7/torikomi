// Package setup installs the external tools TF-importium drives. It prefers
// Homebrew (hash-verified bottles), falls back to a checksum-verified direct
// download where the project publishes checksums, and otherwise prints the
// official install page. Nothing is installed without a confirmation.
package setup

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"tf-importium/internal/provider"
)

// BinDir is where direct downloads go; main() puts it on PATH.
func BinDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".tf-importium", "bin")
}

type tool struct {
	name   string
	brew   string // formula, or tap/formula
	cask   bool
	manual string
}

var tools = map[string]tool{
	"terraform":   {name: "terraform", brew: "hashicorp/tap/terraform", manual: "https://developer.hashicorp.com/terraform/install"},
	"terraformer": {name: "terraformer", brew: "terraformer", manual: "https://github.com/GoogleCloudPlatform/terraformer#installation"},
	"aztfexport":  {name: "aztfexport", brew: "aztfexport", manual: "https://github.com/Azure/aztfexport#install"},
	"aws":         {name: "aws", brew: "awscli", manual: "https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html"},
	"gcloud":      {name: "gcloud", brew: "google-cloud-sdk", cask: true, manual: "https://cloud.google.com/sdk/docs/install"},
	"az":          {name: "az", brew: "azure-cli", manual: "https://learn.microsoft.com/cli/azure/install-azure-cli"},
}

type Method string

const (
	Brew     Method = "brew"
	Download Method = "download"
	Manual   Method = "manual"
)

type Action struct {
	Tool       string
	Method     Method
	Describe   string // what will run, shown before confirmation
	Unverified bool   // no published checksum
	provider   string
}

// Missing lists the tools still needed for the given providers.
func Missing(ps []provider.Provider) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range ps {
		for _, b := range provider.Missing(p) {
			if !seen[b] {
				seen[b] = true
				out = append(out, b)
			}
		}
	}
	sort.Strings(out)
	return out
}

// Plan decides how each missing tool would be installed on this machine.
func Plan(missing []string, hasBrew bool, goos string) []Action {
	var out []Action
	for _, name := range missing {
		t, ok := tools[name]
		if !ok {
			continue
		}
		switch {
		case hasBrew && goos != "windows":
			args := "brew install " + t.brew
			if t.cask {
				args = "brew install --cask " + t.brew
			}
			out = append(out, Action{Tool: name, Method: Brew, Describe: args})
		case name == "aztfexport":
			out = append(out, Action{Tool: name, Method: Download,
				Describe: "download the release zip from github.com/Azure/aztfexport and verify it against the published SHA256SUMS"})
		case name == "terraformer":
			out = append(out, Action{Tool: name, Method: Download, Unverified: true,
				Describe: "download the release binary from github.com/GoogleCloudPlatform/terraformer (the project publishes no checksum, so it cannot be verified)"})
		default:
			out = append(out, Action{Tool: name, Method: Manual, Describe: "install it yourself: " + t.manual})
		}
	}
	return out
}

func HasBrew() bool { _, err := exec.LookPath("brew"); return err == nil }

// Run executes one action. Manual actions only report.
func Run(ctx context.Context, a Action, log io.Writer) error {
	t := tools[a.Tool]
	switch a.Method {
	case Brew:
		args := []string{"install"}
		if t.cask {
			args = append(args, "--cask")
		}
		args = append(args, t.brew)
		cmd := exec.CommandContext(ctx, "brew", args...)
		cmd.Stdout, cmd.Stderr = log, log
		return cmd.Run()
	case Download:
		switch a.Tool {
		case "aztfexport":
			return downloadAztfexport(ctx, log)
		case "terraformer":
			return downloadTerraformer(ctx, log)
		}
	}
	return fmt.Errorf("%s needs a manual install: %s", a.Tool, t.manual)
}

type release struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

func latest(ctx context.Context, repo string) (*release, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	req.Header.Set("User-Agent", "tf-importium-setup")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("github api %d", resp.StatusCode)
	}
	var r release
	return &r, json.NewDecoder(resp.Body).Decode(&r)
}

func get(ctx context.Context, url string, max int64) ([]byte, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("User-Agent", "tf-importium-setup")
	c := &http.Client{Timeout: 20 * time.Minute}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("download %s: %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, max))
}

// VerifySHA256 checks data against a `sha256sum`-style listing for name.
func VerifySHA256(data []byte, sums, name string) error {
	for _, line := range strings.Split(sums, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			got := sha256.Sum256(data)
			if strings.EqualFold(hex.EncodeToString(got[:]), f[0]) {
				return nil
			}
			return fmt.Errorf("checksum mismatch for %s: refusing to install", name)
		}
	}
	return fmt.Errorf("no checksum listed for %s", name)
}

func downloadAztfexport(ctx context.Context, log io.Writer) error {
	rel, err := latest(ctx, "Azure/aztfexport")
	if err != nil {
		return err
	}
	zipName := fmt.Sprintf("aztfexport_%s_%s_%s.zip", rel.Tag, runtime.GOOS, runtime.GOARCH)
	var zipURL, sumURL string
	for _, a := range rel.Assets {
		switch a.Name {
		case zipName:
			zipURL = a.URL
		case "aztfexport_SHA256SUMS":
			sumURL = a.URL
		}
	}
	if zipURL == "" || sumURL == "" {
		return fmt.Errorf("no aztfexport build for %s/%s in %s", runtime.GOOS, runtime.GOARCH, rel.Tag)
	}
	fmt.Fprintf(log, "downloading %s\n", zipName)
	data, err := get(ctx, zipURL, 200<<20)
	if err != nil {
		return err
	}
	sums, err := get(ctx, sumURL, 1<<20)
	if err != nil {
		return err
	}
	if err := VerifySHA256(data, string(sums), zipName); err != nil {
		return err
	}
	fmt.Fprintln(log, "checksum ok")
	zr, err := zip.NewReader(strings.NewReader(string(data)), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		if filepath.Base(f.Name) != "aztfexport" && filepath.Base(f.Name) != "aztfexport.exe" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		defer rc.Close()
		return writeBin("aztfexport", rc)
	}
	return errors.New("aztfexport binary not found in the archive")
}

func downloadTerraformer(ctx context.Context, log io.Writer) error {
	rel, err := latest(ctx, "GoogleCloudPlatform/terraformer")
	if err != nil {
		return err
	}
	// one provider-specific build per cloud would be smaller, but a single
	// binary covers every cloud the user may scan next
	name := fmt.Sprintf("terraformer-all-%s-%s", runtime.GOOS, runtime.GOARCH)
	for _, a := range rel.Assets {
		if a.Name == name {
			fmt.Fprintf(log, "downloading %s (%d MB, no checksum published)\n", name, a.Size>>20)
			req, _ := http.NewRequestWithContext(ctx, "GET", a.URL, nil)
			req.Header.Set("User-Agent", "tf-importium-setup")
			resp, err := (&http.Client{Timeout: 30 * time.Minute}).Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				return fmt.Errorf("download: %d", resp.StatusCode)
			}
			return writeBin("terraformer", resp.Body) // streamed to disk, not buffered
		}
	}
	return fmt.Errorf("no terraformer build for %s/%s", runtime.GOOS, runtime.GOARCH)
}

func writeBin(name string, r io.Reader) error {
	if err := os.MkdirAll(BinDir(), 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(BinDir(), name+".part")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(r, 1<<30+1<<29)); err != nil {
		f.Close()
		return err
	}
	f.Close()
	return os.Rename(tmp, filepath.Join(BinDir(), name))
}
