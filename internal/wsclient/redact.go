package wsclient

import (
	"encoding/json"
	"regexp"
	"strings"
)

// messageRedactRegexps mirrors client.messageRedactRegexps, patterns
// that catch secret material in error message bodies even when the
// key-name match misses (headers with hyphens, URLs with basic-auth,
// bearer tokens). Kept in sync manually with the REST client copy.
var messageRedactRegexps = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(\b[a-z][a-z0-9+\-.]*://[^\s:@/]*:)([^@\s/]+)(@)`),
	// Bearer regex runs BEFORE the header regex so an
	// "Authorization: Bearer xxx" string has the token clipped first.
	regexp.MustCompile(`(?i)(\bBearer\s+)([A-Za-z0-9._\-+/=]+)`),
	regexp.MustCompile(`(?i)(\b(?:authorization|x-api-key|x-auth-token|cookie|set-cookie)\s*[:=]\s*)([^\r\n,;"']+)`),
}

// sensitiveKeyFragments mirrors client.sensitiveKeyFragments. We keep a
// duplicate copy in this package rather than importing the REST client
// because the REST package is being deleted in v2.1, duplicating the
// list now lets the wsclient stand alone without an awkward inter-
// package dependency for a 30-element slice.
//
// Whenever a new Sensitive: true attribute is added to internal/resources/,
// add the matching fragment here AND in client/redact.go. A small
// invariant test in internal/wsclient/redact_test.go enforces parity.
var sensitiveKeyFragments = []string{
	"password",
	"passwd",
	"secret",
	"privatekey",
	"private_key",
	"privkey",
	"dhchap_key",
	"dhchap_ctrl_key",
	"apikey",
	"api_key",
	"token",
	"bearer",
	"auth",
	"credential",
	"passphrase",
	"encryption_key",
	"key_material",
	"shared_key",
	"preshared",
	"pre_shared",
	"aws_secret_access_key",
	"aws_session_token",
	"client_secret",
	"refresh_token",
	"access_token",
	"session_token",
	// Added 2026-06-08 after the property-based redactor tests
	// surfaced ACME account_key as a leak.
	"account_key",
	// "file" was considered but rejected: substring match would
	// trigger on "filesystem", "file_path", "file_size" and break
	// real error messages. Kerberos keytab.file is schema-Sensitive
	// which covers Terraform state/plan output; deeper coverage
	// tracked separately.
}

// harmlessPhrase matches text with a sensitive fragment that introduces no secret.
//
//   - The names of the password rules of truenas_system_security and the way
//     TrueNAS writes about them. They say how a password has to look and hold
//     none, and without them an error could not say which rule is wrong. The
//     word has to end there: "password agent007" is not about an age.
//   - The refusal to delete an iSCSI login that a target uses. It has only the
//     ID of the login.
var harmlessPhrase = regexp.MustCompile(`(?i)password[ _](?:age|complexity|history|lengths?)(?:[^a-z0-9]|$)` +
	`|authorized access of [0-9]+ is being used by`)

// sensitiveWord finds the first sensitive fragment in a message.
var sensitiveWord = regexp.MustCompile(`(?i)` + strings.Join(sensitiveKeyFragments, "|"))

// refusedArgument matches how TrueNAS names the argument that it refuses:
// "[EINVAL] user_create.password: ". A name holds no secret.
var refusedArgument = regexp.MustCompile(`\[E[A-Z0-9]+\] [\w.-]+: `)

// redactedPlaceholder is what replaces a sensitive value.
const redactedPlaceholder = "[REDACTED]"

// isSensitiveKey reports whether a JSON key looks sensitive.
// Case-insensitive, substring match.
func isSensitiveKey(key string) bool {
	low := strings.ToLower(key)
	for _, frag := range sensitiveKeyFragments {
		if strings.Contains(low, frag) {
			return true
		}
	}
	return false
}

// redactJSONBody walks any JSON it can parse, replaces sensitive
// field values with "[REDACTED]", and returns the result re-serialized.
// On non-JSON input, returns the input verbatim up to 512 bytes with a
// "non-JSON" marker so a binary or HTML error page cannot dump
// unbounded data into a diagnostic.
//
// Called from RPCError construction and from the result-marshaling
// path before any value reaches Diagnostics or tflog.
func redactJSONBody(body []byte) []byte {
	if len(body) == 0 {
		return body
	}
	var parsed interface{} // nosemgrep: go.lang.security.deserialization.unsafe-deserialization-interface.go-unsafe-deserialization-interface
	if err := json.Unmarshal(body, &parsed); err != nil {
		if len(body) > 512 {
			return append([]byte("[non-JSON body, truncated] "), body[:512]...)
		}
		return body
	}
	redacted := walkRedact(parsed)
	out, _ := json.Marshal(redacted)
	return out
}

// walkRedact recursively replaces the value of any map entry whose key
// matches isSensitiveKey. Lists and nested maps are walked; string
// values that themselves parse as JSON are recursively redacted then
// re-marshaled (catches TrueNAS' settings_json / attributes_json
// pattern where a secret can be buried inside a JSON-string attribute).
// Scalars and non-JSON strings pass through unchanged when the
// surrounding key is not sensitive.
func walkRedact(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, val := range t {
			if isSensitiveKey(k) {
				out[k] = redactedPlaceholder
				continue
			}
			out[k] = walkRedact(val)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, val := range t {
			out[i] = walkRedact(val)
		}
		return out
	case string:
		// JSON-in-string carve-out: when the value LOOKS like a
		// JSON object/array, recurse and re-marshal so secrets
		// buried inside (e.g. `"settings_json":"{...}"`) get hit.
		s := strings.TrimSpace(t)
		if len(s) >= 2 && (s[0] == '{' || s[0] == '[') {
			var inner interface{} // nosemgrep: go.lang.security.deserialization.unsafe-deserialization-interface.go-unsafe-deserialization-interface
			if err := json.Unmarshal([]byte(t), &inner); err == nil {
				redactedInner := walkRedact(inner)
				if out, mErr := json.Marshal(redactedInner); mErr == nil {
					return string(out)
				}
			}
		}
		// Even on plain strings, scrub bearer/basic-auth/header
		// patterns. TrueNAS middleware traces echo raw tokens into
		// otherwise-innocent string values (`"trace":"...Bearer
		// eyJ…"`); the JSON-key matcher misses these because the
		// surrounding key is harmless.
		redacted := t
		for _, re := range messageRedactRegexps {
			redacted = re.ReplaceAllString(redacted, "${1}"+redactedPlaceholder+"${3}")
		}
		return redacted
	default:
		return v
	}
}

// redactMessage cuts a parsed error message at the first word that may
// introduce a secret, such as `<sensitive-key>=<value>` or
// `'<sensitive-key>': '<value>'`. The name of a refused argument stays.
// TrueNAS middlewared sometimes echoes offending request fields in
// validation errors; this catches the common case. Best-effort -
// key-based body redaction in redactJSONBody is authoritative.
func redactMessage(msg string) string {
	if msg == "" {
		return msg
	}
	// Pattern-based pass first, catches URLs with basic-auth,
	// header values with hyphens (X-API-Key, Authorization), and
	// bare Bearer tokens that the key-fragment match would miss.
	for _, re := range messageRedactRegexps {
		msg = re.ReplaceAllString(msg, "${1}"+redactedPlaceholder+"${3}")
	}
	word := sensitiveWord.FindStringIndex(harmlessPhrase.ReplaceAllStringFunc(msg, func(phrase string) string {
		return strings.Repeat("-", len(phrase))
	}))
	if word == nil {
		return msg
	}
	cut := word[0]
	for _, name := range refusedArgument.FindAllStringIndex(msg, -1) {
		if name[0] < cut && cut < name[1] {
			cut = name[1]
		}
	}
	return msg[:cut] + redactedPlaceholder
}
