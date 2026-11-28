package redact

import (
	"math"
	"regexp"
	"strings"
	"unicode"
)

// Options configures optional cleaning passes on exported transcripts.
type Options struct {
	RedactSecrets bool
	StripNoise    bool
	ShortenPaths  bool
}

type rule struct {
	re          *regexp.Regexp
	replacement string
	fn          func([]string) (string, bool)
}

var (
	placeholderValues = map[string]bool{
		"true": true, "false": true, "null": true, "none": true, "nil": true, "undefined": true,
		"required": true, "optional": true, "string": true, "str": true, "int": true, "integer": true,
		"number": true, "bool": true, "boolean": true, "object": true, "array": true, "env": true,
		"xxx": true, "xxxx": true, "xxxxx": true, "redacted": true, "changeme": true, "placeholder": true,
		"example": true, "your_api_key": true, "your-api-key": true, "yourkey": true, "password": true,
		"secret": true, "token": true, "default": true, "empty": true, "unset": true, "include": true,
		"omit": true, "same-origin": true, "inherit": true, "auto": true, "hidden": true, "sha256": true,
		"hmac": true, "utf-8": true, "utf8": true, "base64": true, "hex": true, "json": true, "text": true,
		"bearer": true, "basic": true, "oauth": true, "jwt": true,
	}

	notSecretKeyRE = regexp.MustCompile(`(?i)(tokens|_count|count_|_limit|limit_|_type|type_|_name|name_|_url|url_|_file|file_|_path|path_|_len|length|expir|usage|budget|max_|_max|min_|_min|total|ttl|_ms|_s$|_at$|_id$|header|endpoint|provider|scope|_env$|_var$|prefix)`)
	identValueRE   = regexp.MustCompile(`^(?:[a-z]+(?:[A-Z][a-z]*)+|[a-z]+(?:_[a-z]+)+|[A-Z][A-Z_]+|(?:self|this|cls|args|opts|config|ctx)\.[A-Za-z0-9_.]+|[a-z]+(?:\.[a-z]+)+|[A-Za-z_][A-Za-z0-9_]*\(.*)$`)
	emailKeepRE    = regexp.MustCompile(`(?i)^(?:noreply@anthropic\.com|noreply@github\.com|git@github\.com|git@gitlab\.com|git@bitbucket\.org|git@ssh\.dev\.azure\.com|[^@]+@(?:example|test)\.(?:com|org|net))$`)
	pieceRE        = regexp.MustCompile(`[A-Z]?[a-z]+|[A-Z]+|\d+`)
	digitsRE       = regexp.MustCompile(`\D`)

	// Injected harness XML wrappers and boilerplate.
	injectedBlockRE = regexp.MustCompile(`(?s)<(system-reminder|local-command-caveat|local-command-stdout|local-command-stderr|bash-stdout|bash-stderr|user-prompt-submit-hook|environment_context|user_instructions|INSTRUCTIONS|heartbeat|recommended_plugins|turn_aborted|user_shell_command|task-notification|command-message|ide_context|skill|subagent_notification|automation_context|goal_context|collaboration_mode|permissions instructions|apps_instructions|plugins_instructions|skills_instructions)(?:\s[^>]*)?>.*?</(?:system-reminder|local-command-caveat|local-command-stdout|local-command-stderr|bash-stdout|bash-stderr|user-prompt-submit-hook|environment_context|user_instructions|INSTRUCTIONS|heartbeat|recommended_plugins|turn_aborted|user_shell_command|task-notification|command-message|ide_context|skill|subagent_notification|automation_context|goal_context|collaboration_mode|permissions instructions|apps_instructions|plugins_instructions|skills_instructions)>`)
	pastedBlockRE   = regexp.MustCompile(`(?s)<pasted_content[^>]*>(.*?)</pasted_content>`)

	// Absolute UNIX / home / Windows path shortening.
	unixPathRE = regexp.MustCompile(`(?:^|[\s"'(\[=:])((?:/(?:Users|home|var|opt|etc|mnt|srv|private|Volumes)|~)/[^\s'"` + "`" + `<>|;,(){}\[\]*?=&:]+)`)
	winPathRE  = regexp.MustCompile(`(?i)(?:^|[\s"'(\[=:])([a-z]:\\(?:[^\\/\s'"<>|*?:()]+\\)+[^\\/\s'"<>|*?:()]+)`)
)

var secretRules = []rule{
	// Private keys (PEM blocks)
	{
		re:          regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|$)`),
		replacement: "[REDACTED_PRIVATE_KEY]",
	},
	// URL embedded credentials (https://user:pass@host)
	{
		re:          regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.\-]{1,20}://)[^\s/@:'"<>\[\]]{1,256}:[^\s/@'"<>\[\]]{1,256}@`),
		replacement: "${1}[REDACTED_URL_CREDENTIALS]@",
	},
	// Anthropic API keys
	{
		re:          regexp.MustCompile(`\bsk-ant-[a-zA-Z0-9_-]{20,}`),
		replacement: "[REDACTED_ANTHROPIC_KEY]",
	},
	// OpenAI API keys (sk-proj-..., sk-svcacct-..., sk-...)
	{
		re:          regexp.MustCompile(`\bsk-(?:proj-|svcacct-|admin-)?[a-zA-Z0-9_-]{24,}`),
		replacement: "[REDACTED_OPENAI_KEY]",
	},
	// OpenRouter keys
	{
		re:          regexp.MustCompile(`\bsk-or-v1-[a-zA-Z0-9]{32,}`),
		replacement: "[REDACTED_API_KEY]",
	},
	// GitHub tokens
	{
		re:          regexp.MustCompile(`\b(?:gh[pousr]_[a-zA-Z0-9]{20,}|github_pat_[a-zA-Z0-9_]{20,})\b`),
		replacement: "[REDACTED_GITHUB_TOKEN]",
	},
	// AWS access keys
	{
		re:          regexp.MustCompile(`\b(?:AKIA|ASIA|ABIA|ACCA|AGPA|AIDA|AROA|ANPA|ANVA|AIPA)[0-9A-Z]{16}\b`),
		replacement: "[REDACTED_AWS_KEY]",
	},
	// Slack tokens & webhooks
	{
		re:          regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{10,}\b|\bxapp-\d-[A-Za-z0-9\-]{10,}\b|https://hooks\.slack\.com/(?:services|workflows|triggers)/[A-Za-z0-9/_\-]+`),
		replacement: "[REDACTED_SLACK_TOKEN]",
	},
	// Stripe keys & webhook secrets
	{
		re:          regexp.MustCompile(`\b(?:sk|rk|pk)_(?:live|test)_[A-Za-z0-9]{10,}\b|\bwhsec_[A-Za-z0-9]{20,}\b`),
		replacement: "[REDACTED_STRIPE_KEY]",
	},
	// Google API & OAuth keys
	{
		re:          regexp.MustCompile(`\bAIza[0-9A-Za-z\-_]{35}\b|\bya29\.[0-9A-Za-z_\-]{20,}|\bGOCSPX-[A-Za-z0-9_\-]{20,}`),
		replacement: "[REDACTED_GOOGLE_KEY]",
	},
	// Other well-known provider tokens (HF, npm, GitLab, DO, SendGrid, Groq, xAI, Perplexity, Replicate, Linear, Notion, Docker, PyPI, Age, PostHog)
	{
		re: regexp.MustCompile(`\b(?:hf_[A-Za-z0-9]{30,}|npm_[A-Za-z0-9]{36}|glpat-[A-Za-z0-9_\-]{20,}|do[por]_v1_[a-f0-9]{64}|SG\.[A-Za-z0-9_\-]{16,}\.[A-Za-z0-9_\-]{16,}|gsk_[A-Za-z0-9]{40,}|xai-[A-Za-z0-9]{40,}|pplx-[A-Za-z0-9]{40,}|r8_[A-Za-z0-9]{30,}|lin_api_[A-Za-z0-9]{30,}|ntn_[A-Za-z0-9]{40,}|ph[cx]_[A-Za-z0-9]{30,}|dckr_pat_[A-Za-z0-9_\-]{20,}|pypi-[A-Za-z0-9_\-]{50,}|AGE-SECRET-KEY-1[A-Z0-9]{50,})\b`),
		replacement: "[REDACTED_API_KEY]",
	},
	// Auth headers & Bearer tokens
	{
		re:          regexp.MustCompile(`(?i)((?:proxy-)?authorization\s*[:=]\s*(?:bearer|basic|token|digest)\s+|x-api-key\s*[:=]\s*|x-auth-token\s*[:=]\s*|x-goog-api-key\s*[:=]\s*)([A-Za-z0-9._~+/\-]{12,}=*)`),
		replacement: "${1}[REDACTED_BEARER]",
	},
	// Cookies
	{
		re: regexp.MustCompile(`(?i)\b((?:set-)?cookie["']?[ \t]*[:=][ \t]*["'` + "`" + `]?)([^\r\n"'` + "`" + `]{12,})`),
		fn: func(m []string) (string, bool) {
			v := strings.TrimSpace(m[2])
			if strings.HasPrefix(v, "$") || strings.HasPrefix(v, "{") || strings.HasPrefix(v, "[REDACTED") || strings.Contains(v, "(") {
				return "", false
			}
			if !strings.Contains(v, "=") && len(v) < 16 {
				return "", false
			}
			return m[1] + "[REDACTED_COOKIE]", true
		},
	},
	// JWTs
	{
		re:          regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
		replacement: "[REDACTED_JWT]",
	},
	// Query-string secret parameters
	{
		re: regexp.MustCompile(`(?i)([?&](?:access_token|refresh_token|id_token|token|api_key|apikey|secret|sig|signature|password|client_secret)=)([^&#\s"'<>\[\]]{6,})`),
		fn: func(m []string) (string, bool) {
			if strings.HasPrefix(m[2], "[REDACTED") || strings.HasPrefix(m[2], "$") || strings.HasPrefix(m[2], "{") {
				return "", false
			}
			return m[1] + "[REDACTED_SECRET]", true
		},
	},
	// Generic KEY=value secrets in .env or shell exports with false-positive filtering
	{
		re: regexp.MustCompile(`(?im)\b((?:[A-Za-z0-9]+[_\-.])*(?:API_KEY|SECRET_KEY|ACCESS_TOKEN|AUTH_TOKEN|PRIVATE_KEY|PASSWORD|DB_PASS|DATABASE_URL|CLIENT_SECRET|PASSPHRASE|ACCESS_KEY|AUTH_KEY|SESSION_TOKEN))(["']?\s*[:=]\s*["']?)([^\s'"\n,;)}\]<>]{8,})`),
		fn: func(m []string) (string, bool) {
			key, sep, val := m[1], m[2], m[3]
			low := strings.ToLower(strings.TrimSpace(val))
			if placeholderValues[low] ||
				strings.HasPrefix(low, "$") ||
				strings.HasPrefix(low, "{{") ||
				strings.HasPrefix(low, "${") ||
				strings.HasPrefix(low, "process.env") ||
				strings.HasPrefix(low, "os.environ") ||
				strings.HasPrefix(low, "os.getenv") ||
				strings.HasPrefix(low, "[redacted") ||
				notSecretKeyRE.MatchString(key) ||
				identValueRE.MatchString(val) ||
				distinctChars(val) < 4 {
				return "", false
			}
			return key + sep + "[REDACTED_SECRET]", true
		},
	},
	// Email addresses (skipping well-known noreply/example addresses)
	{
		re: regexp.MustCompile(`\b[A-Za-z0-9._%+\-]{1,64}@[A-Za-z0-9](?:[A-Za-z0-9\-]{0,62}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9\-]{0,62}[A-Za-z0-9])?)*\.[A-Za-z]{2,24}\b`),
		fn: func(m []string) (string, bool) {
			if emailKeepRE.MatchString(m[0]) {
				return "", false
			}
			return "[REDACTED_EMAIL]", true
		},
	},
	// Local / Tailscale / internal hostnames
	{
		re:          regexp.MustCompile(`(?i)\b[a-z0-9](?:[a-z0-9\-]{0,61}[a-z0-9])?(?:\.[a-z0-9\-]+)*\.(?:local|home\.arpa|ts\.net)\b|\b[a-z0-9\-]+\.[a-z0-9\-]+(?:\.[a-z0-9\-]+)*\.(?:lan|internal|intranet|corp)\b`),
		replacement: "[REDACTED_HOST]",
	},
	// Non-loopback IPv4 addresses
	{
		re: regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\b`),
		fn: func(m []string) (string, bool) {
			ip := m[0]
			if strings.HasPrefix(ip, "127.") || ip == "0.0.0.0" || ip == "255.255.255.255" || strings.HasPrefix(ip, "255.255.") {
				return "", false
			}
			return "[REDACTED_IP]", true
		},
	},
	// Luhn-verified credit card numbers
	{
		re: regexp.MustCompile(`\b(?:\d{13,19}|\d{4}[ \-]\d{4}[ \-]\d{4}[ \-]\d{4})\b`),
		fn: func(m []string) (string, bool) {
			digits := digitsRE.ReplaceAllString(m[0], "")
			if len(digits) >= 13 && len(digits) <= 19 && strings.ContainsRune("3456", rune(digits[0])) && luhnValid(digits) {
				return "[REDACTED_CARD]", true
			}
			return "", false
		},
	},
	// High-entropy random tokens (skipping identifiers & wordy strings)
	{
		re: regexp.MustCompile(`\b[A-Za-z0-9+/_\-]{24,}={0,2}\b`),
		fn: func(m []string) (string, bool) {
			s := m[0]
			if strings.Contains(s, "REDACTED") {
				return "", false
			}
			core := strings.TrimRight(s, "=")
			var digits, upper, lower int
			for _, r := range core {
				switch {
				case unicode.IsDigit(r):
					digits++
				case unicode.IsUpper(r):
					upper++
				case unicode.IsLower(r):
					lower++
				}
			}
			if digits == 0 && upper == 0 {
				return "", false
			}
			if isWordy(core) {
				return "", false
			}
			e := shannonEntropy(core)
			if (len(core) >= 24 && e >= 4.0 && digits >= 2 && (upper+lower) >= 6) || (len(core) >= 40 && e >= 4.3) {
				return "[REDACTED_HIGH_ENTROPY]", true
			}
			return "", false
		},
	},
}

// Text scrubs likely credentials, secrets, and personal network/email identifiers
// from text before exporting training data. Raw archived files are never modified.
func Text(s string) string {
	return Clean(s, Options{RedactSecrets: true})
}

// Clean applies the configured redaction, noise-stripping, and path-shortening passes.
func Clean(s string, opts Options) string {
	if s == "" {
		return s
	}
	out := s
	if opts.StripNoise {
		out = StripInjectedNoise(out)
	}
	if opts.RedactSecrets {
		for _, r := range secretRules {
			if r.fn != nil {
				out = replaceAllSubmatchFunc(r.re, out, r.fn)
			} else {
				out = r.re.ReplaceAllString(out, r.replacement)
			}
		}
	}
	if opts.ShortenPaths {
		out = ShortenPaths(out)
	}
	return out
}

// StripInjectedNoise replaces harness-injected XML blocks and large pasted wrappers with short markers.
func StripInjectedNoise(s string) string {
	if s == "" {
		return s
	}
	out := injectedBlockRE.ReplaceAllString(s, "[injected: $1]")
	out = pastedBlockRE.ReplaceAllStringFunc(out, func(match string) string {
		sub := pastedBlockRE.FindStringSubmatch(match)
		if len(sub) < 2 {
			return "[pasted text]"
		}
		return "[pasted text, " + itoa(len(sub[1])) + " chars]"
	})
	return out
}

// ShortenPaths collapses absolute filesystem paths to their final segment ("…/filename").
func ShortenPaths(s string) string {
	if s == "" {
		return s
	}
	out := replaceAllSubmatchFunc(unixPathRE, s, func(m []string) (string, bool) {
		full := m[0]
		pathPart := m[1]
		prefix := full[:len(full)-len(pathPart)]
		trimmed := strings.TrimRight(pathPart, "/")
		idx := strings.LastIndex(trimmed, "/")
		if idx <= 0 {
			return "", false
		}
		return prefix + "…/" + trimmed[idx+1:], true
	})
	out = replaceAllSubmatchFunc(winPathRE, out, func(m []string) (string, bool) {
		full := m[0]
		pathPart := m[1]
		prefix := full[:len(full)-len(pathPart)]
		trimmed := strings.TrimRight(pathPart, `\`)
		idx := strings.LastIndex(trimmed, `\`)
		if idx <= 0 {
			return "", false
		}
		return prefix + `…\` + trimmed[idx+1:], true
	})
	return out
}

func replaceAllSubmatchFunc(re *regexp.Regexp, src string, fn func([]string) (string, bool)) string {
	idxs := re.FindAllStringSubmatchIndex(src, -1)
	if len(idxs) == 0 {
		return src
	}
	var b strings.Builder
	b.Grow(len(src))
	last := 0
	for _, loc := range idxs {
		b.WriteString(src[last:loc[0]])
		groups := make([]string, len(loc)/2)
		for i := 0; i < len(loc); i += 2 {
			if loc[i] >= 0 && loc[i+1] >= 0 {
				groups[i/2] = src[loc[i]:loc[i+1]]
			}
		}
		if repl, ok := fn(groups); ok {
			b.WriteString(repl)
		} else {
			b.WriteString(src[loc[0]:loc[1]])
		}
		last = loc[1]
	}
	b.WriteString(src[last:])
	return b.String()
}

func shannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	counts := make(map[rune]int)
	total := 0
	for _, r := range s {
		counts[r]++
		total++
	}
	var h float64
	n := float64(total)
	for _, c := range counts {
		p := float64(c) / n
		h -= p * math.Log2(p)
	}
	return h
}

func isWordy(s string) bool {
	pieces := pieceRE.FindAllString(s, -1)
	if len(pieces) == 0 {
		return false
	}
	total := 0
	for _, p := range pieces {
		total += len(p)
	}
	return float64(total)/float64(len(pieces)) >= 3.0
}

func distinctChars(s string) int {
	seen := make(map[rune]struct{}, len(s))
	for _, r := range s {
		seen[r] = struct{}{}
	}
	return len(seen)
}

func luhnValid(digits string) bool {
	sum := 0
	alt := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	return sum%10 == 0
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
