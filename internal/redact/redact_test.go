package redact_test

import (
	"strings"
	"testing"

	"github.com/lancewilhelm/ai-ledger/internal/redact"
)

func TestRedactSecretsAndFalsePositives(t *testing.T) {
	in := strings.Join([]string{
		"url=https://admin:supersecret99@db.example.com/app",
		"email=alice@company.io noreply@github.com",
		"host=mac-mini.tail1234.ts.net ip=10.0.4.12 local=127.0.0.1",
		"stripe=sk_live_abc1234567890xyz",
		"query=https://api.example.com/v1?access_token=tok_998877665544332211",
		"safe_code=process.env.API_KEY",
		"API_KEY=myActualSecretValue9988",
		"ident=handleUserProfileUpdateController",
		"entropy=aB9kL2mN8pQ4rS7tU1vW5xY3zZ6cD0",
	}, "\n")

	out := redact.Text(in)

	for _, mustHide := range []string{
		"supersecret99",
		"alice@company.io",
		"mac-mini.tail1234.ts.net",
		"10.0.4.12",
		"sk_live_abc1234567890xyz",
		"tok_998877665544332211",
		"myActualSecretValue9988",
		"aB9kL2mN8pQ4rS7tU1vW5xY3zZ6cD0",
	} {
		if strings.Contains(out, mustHide) {
			t.Errorf("expected %q to be redacted, got:\n%s", mustHide, out)
		}
	}

	for _, mustKeep := range []string{
		"noreply@github.com",
		"127.0.0.1",
		"process.env.API_KEY",
		"handleUserProfileUpdateController",
	} {
		if !strings.Contains(out, mustKeep) {
			t.Errorf("expected %q to be preserved, got:\n%s", mustKeep, out)
		}
	}
}

func TestStripNoiseAndShortenPaths(t *testing.T) {
	in := "<system-reminder>secret hook stuff</system-reminder>\nRead /Users/lance/projects/ai-ledger/main.go and ~/secret/notes.md\n<pasted_content>hello world</pasted_content>"
	out := redact.Clean(in, redact.Options{
		RedactSecrets: true,
		StripNoise:    true,
		ShortenPaths:  true,
	})
	if strings.Contains(out, "secret hook stuff") {
		t.Errorf("expected system-reminder to be stripped: %s", out)
	}
	if !strings.Contains(out, "[injected: system-reminder]") {
		t.Errorf("expected injected marker: %s", out)
	}
	if !strings.Contains(out, "…/main.go") || !strings.Contains(out, "…/notes.md") {
		t.Errorf("expected shortened paths: %s", out)
	}
	if !strings.Contains(out, "[pasted text, 11 chars]") {
		t.Errorf("expected pasted text marker: %s", out)
	}
}
