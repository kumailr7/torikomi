package analyze

import (
	"regexp"
	"strings"
)

const Mask = "«redacted»"

var (
	secretKey = regexp.MustCompile(`(?i)(^|[._])(pass(word)?|passwd|secret|token|private_?key|access_?key|secret_?key|api_?key|connection_?string|credential|client_?secret|sas|certificate_?body|certificate_?chain|user_?data|primary_?key|secondary_?key|master_?password|admin_?password)([._]|$)`)
	secretVal = []*regexp.Regexp{
		regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
		regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
		regexp.MustCompile(`(?i)\bAccountKey=[A-Za-z0-9+/=]{20,}`),
		regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}`),
		regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`),
		regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`),
	}
)

// Redact masks sensitive attributes and drops empty ones. It returns the safe
// map and how many values were masked. Everything that leaves the process
// (UI, agent prompt, checklist.json) goes through here.
func Redact(attrs map[string]string) (map[string]string, int) {
	safe := make(map[string]string, len(attrs))
	n := 0
	for k, v := range attrs {
		if v == "" || v == "null" {
			continue
		}
		if secretKey.MatchString(k) {
			safe[k] = Mask
			n++
			continue
		}
		masked := false
		for _, re := range secretVal {
			if re.MatchString(v) {
				masked = true
				break
			}
		}
		if masked {
			safe[k] = Mask
			n++
			continue
		}
		if len(v) > 160 {
			v = v[:160] + "…"
		}
		safe[k] = strings.TrimSpace(v)
	}
	return safe, n
}
