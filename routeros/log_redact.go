package routeros

import (
	"encoding/json"
	neturl "net/url"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/go-routeros/routeros/v3"
	"github.com/go-routeros/routeros/v3/proto"
	"github.com/terraform-routeros/terraform-provider-routeros/internal/schema"
)

// Debug logs carry request and response bodies, and those carry secrets: a
// password written to a PPP secret, a WireGuard private key the router reads
// back. Sensitive only keeps a value out of plan and apply output. With
// TF_LOG=DEBUG both transports used to write these bodies to the log verbatim,
// which puts credentials into local logs and CI output.
//
// The helpers here replace the value of every field that the provider, a
// resource or a data source marks Sensitive, matched by its RouterOS name,
// before a body is logged. Only the log is redacted: what is sent to the router
// and what is decoded from its reply are left exactly as they were.
//
// Matching is by name across the whole provider, so a field that is sensitive in
// one resource is redacted wherever that name appears. That errs towards hiding
// too much in a debug log, which is the side to err on.

const redactedValue = "***"

var (
	sensitiveNamesOnce sync.Once
	sensitiveNames     map[string]struct{}
	sensitiveJSONField *regexp.Regexp
)

func loadSensitiveNames() {
	sensitiveNamesOnce.Do(func() {
		sensitiveNames = map[string]struct{}{}

		p := Provider()
		collectSensitiveNames(p.Schema)
		for _, r := range p.ResourcesMap {
			collectSensitiveNames(r.Schema)
		}
		for _, r := range p.DataSourcesMap {
			collectSensitiveNames(r.Schema)
		}

		// Read-only properties of a container that repeat its environment variables. The schema does not have them.
		sensitiveNames["env-current"] = struct{}{}
		sensitiveNames["config-json"] = struct{}{}
		// The router name of value_wo of routeros_container_envs.
		sensitiveNames["value"] = struct{}{}

		// A sensitive attribute renamed in the drift table is sent under its router name.
		for _, attrs := range driftAttributeSlice {
			for _, attr := range attrs {
				if _, ok := sensitiveNames[SnakeToKebab(attr.TF)]; ok {
					sensitiveNames[SnakeToKebab(attr.MT)] = struct{}{}
				}
			}
		}

		names := make([]string, 0, len(sensitiveNames))
		for name := range sensitiveNames {
			names = append(names, regexp.QuoteMeta(name))
		}
		sort.Strings(names)

		// A JSON member whose key is a sensitive name -- possibly inside a nested
		// block ("input.auth-key") or marked for unset ("!password") -- and whose
		// value is a non-empty string. An empty value is an unset and has nothing
		// to hide, so it is left as it is rather than logged as if it held a secret.
		// A reply that was cut off can end inside the value.
		sensitiveJSONField = regexp.MustCompile(
			`("!?(?:[a-z0-9/-]+\.)*(?:` + strings.Join(names, "|") + `)"\s*:\s*)"(?:[^"\\]|\\.)+(?:"|\\?$)`)
	})
}

func collectSensitiveNames(s map[string]*schema.Schema) {
	var transform map[string]string
	if ts, ok := s[MetaTransformSet]; ok {
		if def, ok := ts.Default.(string); ok {
			transform = loadTransformSet(def, false)
		}
	}

	for name, field := range s {
		if field.Sensitive || field.WriteOnly {
			sensitiveNames[SnakeToKebab(name)] = struct{}{}

			// The transform set pairs a schema name with a router name; a sensitive
			// field is sent under the router name.
			for a, b := range transform {
				switch name {
				case a:
					sensitiveNames[SnakeToKebab(b)] = struct{}{}
				case b:
					sensitiveNames[SnakeToKebab(a)] = struct{}{}
				}
			}
		}

		if elem, ok := field.Elem.(*schema.Resource); ok {
			collectSensitiveNames(elem.Schema)
		}
	}
}

// isSensitiveName reports whether a RouterOS field name, as it appears on the
// wire, names a sensitive field: "password", "!password" for an unset, or
// "input.auth-key" inside a nested block.
func isSensitiveName(name string) bool {
	loadSensitiveNames()

	name = strings.TrimPrefix(name, "!")
	if _, ok := sensitiveNames[name]; ok {
		return true
	}
	if i := strings.LastIndex(name, "."); i >= 0 {
		_, ok := sensitiveNames[name[i+1:]]
		return ok
	}
	return false
}

// redactAPIWords returns a copy of an API command's words for logging, with the
// value of every sensitive field replaced. That covers attribute words
// ("=name=value") and query words ("?name=value", and "?=name=value",
// "?>name=value", "?<name=value"), which a filtered read or an import builds
// from its filter. The words themselves are what is sent, so they are never
// modified.
func redactAPIWords(words []string) []string {
	out := make([]string, len(words))
	for i, word := range words {
		out[i] = word

		var prefix, rest string
		switch {
		case strings.HasPrefix(word, "="):
			prefix, rest = "=", word[1:]
		case strings.HasPrefix(word, "?"):
			prefix, rest = "?", word[1:]
			if rest != "" && strings.ContainsRune("=<>", rune(rest[0])) {
				prefix, rest = word[:2], rest[1:]
			}
		default:
			continue
		}
		name, value, ok := strings.Cut(rest, "=")
		if ok && value != "" && isSensitiveName(name) {
			out[i] = prefix + name + "=" + redactedValue
		}
	}
	return out
}

// redactURL returns a REST request URL for logs and error messages, with the
// value of every sensitive query parameter replaced. A filtered read or an import
// puts its filter in the query string ("?name=alice&password=..."). Its keys and
// values are URL-escaped, so '&' only separates parameters and every parameter
// is a single "key=value" segment. The URL that is requested is left as it is.
func redactURL(raw string) string {
	base, query, ok := strings.Cut(raw, "?")
	if !ok {
		return raw
	}

	segments := strings.Split(query, "&")
	out := make([]string, 0, len(segments))
	for _, segment := range segments {
		key, value, hasValue := strings.Cut(segment, "=")
		if !hasValue {
			out = append(out, segment)
			continue
		}

		name := key
		if unescaped, err := neturl.QueryUnescape(key); err == nil {
			name = unescaped
		}
		if value != "" && isSensitiveName(name) {
			segment = key + "=" + redactedValue
		}
		out = append(out, segment)
	}

	return base + "?" + strings.Join(out, "&")
}

// redactReply renders an API reply the way Reply.String does, with the value of
// every sensitive field replaced. It works on copies of the sentences' pairs:
// the reply is decoded afterwards and must keep its real values.
func redactReply(r *routeros.Reply) string {
	var sb strings.Builder

	write := func(sen *proto.Sentence) {
		copied := proto.Sentence{Word: sen.Word, Tag: sen.Tag, List: make([]proto.Pair, len(sen.List))}
		for i, pair := range sen.List {
			if pair.Value != "" && isSensitiveName(pair.Key) {
				pair.Value = redactedValue
			}
			copied.List[i] = pair
		}
		sb.WriteString(copied.String())
	}

	for _, sen := range r.Re {
		write(sen)
		sb.WriteRune('\n')
	}
	if r.Done != nil {
		write(r.Done)
	}

	return sb.String()
}

// redactJSON returns a REST body for logging with the value of every sensitive
// string member replaced.
func redactJSON(body []byte) string {
	loadSensitiveNames()
	return sensitiveJSONField.ReplaceAllString(string(body), `$1"`+redactedValue+`"`)
}

// hideSensitiveValues replaces the values of the sensitive fields of a request in a text of the router, which can repeat
// an argument. In a list of the form key=value,key=value it also replaces each value.
func hideSensitiveValues(text string, item MikrotikItem) string {
	var values []string
	for name, value := range item {
		if value == "" || !isSensitiveName(name) {
			continue
		}
		// Only a container variable, which also has a key, can hold a secret in `value`. For a DHCP option, for example, the
		// error has to show it.
		if name == "value" && item["key"] == "" {
			continue
		}
		values = append(values, value)
		for _, pair := range strings.Split(value, ",") {
			if _, part, _ := strings.Cut(pair, "="); strings.ContainsFunc(part, isWordRune) {
				values = append(values, part)
			}
		}
	}
	// A value can be a part of a longer one.
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })

	for _, value := range values {
		if len(value) > 3 {
			text = strings.ReplaceAll(text, value, redactedValue)
			continue
		}
		// Inside of other words, a short value would make the text unreadable.
		pattern := regexp.QuoteMeta(value)
		if isWordRune(rune(value[0])) {
			pattern = `\b` + pattern
		}
		if isWordRune(rune(value[len(value)-1])) {
			pattern += `\b`
		}
		text = regexp.MustCompile(pattern).ReplaceAllLiteralString(text, redactedValue)
	}
	return text
}

func isWordRune(r rune) bool {
	return r == '_' || '0' <= r && r <= '9' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z'
}

// redactErrorBody returns the REST reply to a failed request for logging.
func redactErrorBody(body []byte, item MikrotikItem) string {
	var fields map[string]any
	if json.Unmarshal(body, &fields) != nil {
		return redactJSON([]byte(hideSensitiveValues(string(body), item)))
	}
	// The values are compared after decoding, because JSON escapes quotes.
	for name, field := range fields {
		if text, ok := field.(string); ok {
			fields[name] = hideSensitiveValues(text, item)
		}
	}
	redacted, err := json.Marshal(fields)
	if err != nil {
		return redactedValue
	}
	return redactJSON(redacted)
}

// redactedError is an error of the router without the sensitive values of the request. Callers log it and return it.
type redactedError struct {
	text  string
	cause error
}

func (e *redactedError) Error() string { return e.text }
func (e *redactedError) Unwrap() error { return e.cause }

func redactError(err error, item MikrotikItem) error {
	text := hideSensitiveValues(err.Error(), item)
	if text == err.Error() {
		return err
	}
	return &redactedError{text: text, cause: err}
}
