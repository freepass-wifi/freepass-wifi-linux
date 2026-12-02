package portal

import (
	"fmt"
	"strings"
)

// Field represents an ordered key-value pair for form data, headers, or cookies.
type Field struct {
	Key   string
	Value string
}

// Fields is an ordered slice of key-value pairs, preserving insertion order.
type Fields []Field

// Assign updates an existing key's value or appends a new pair if absent.
func Assign(fields *Fields, key, value string) {
	for i := range *fields {
		if (*fields)[i].Key == key {
			(*fields)[i].Value = value
			return
		}
	}
	*fields = append(*fields, Field{Key: key, Value: value})
}

// Delete removes the first entry matching key from fields, if present.
func Delete(fields *Fields, key string) {
	for i := range *fields {
		if (*fields)[i].Key == key {
			*fields = append((*fields)[:i], (*fields)[i+1:]...)
			return
		}
	}
}

// Lookup returns the first value for key, or empty string and false if absent.
func Lookup(fields Fields, key string) (string, bool) {
	for _, f := range fields {
		if f.Key == key {
			return f.Value, true
		}
	}
	return "", false
}

// QuotePlus encodes a string for application/x-www-form-urlencoded (spaces as '+').
func QuotePlus(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '-' || c == '~' {
			b.WriteByte(c)
		} else if c == ' ' {
			b.WriteByte('+')
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// URLEncode serializes ordered fields as an application/x-www-form-urlencoded body.
func URLEncode(fields Fields) string {
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = QuotePlus(f.Key) + "=" + QuotePlus(f.Value)
	}
	return strings.Join(parts, "&")
}

// Address parses an HTTP URL into scheme, host (including optional port), path, and query.
type Address struct {
	Scheme string
	Host   string
	Path   string
	Query  string
}

// ParseAddress parses raw URL string without altering query parameter order or escaping.
func ParseAddress(raw string) Address {
	var addr Address
	rest := raw
	if sep := strings.Index(rest, "://"); sep >= 0 {
		prefix := rest[:sep]
		if !strings.ContainsAny(prefix, "/?#") {
			addr.Scheme = strings.ToLower(prefix)
			rest = rest[sep+3:]
			end := strings.IndexAny(rest, "/?#")
			if end < 0 {
				end = len(rest)
			}
			addr.Host = rest[:end]
			rest = rest[end:]
		}
	}
	if hash := strings.IndexByte(rest, '#'); hash >= 0 {
		rest = rest[:hash]
	}
	if mark := strings.IndexByte(rest, '?'); mark >= 0 {
		addr.Query = rest[mark+1:]
		rest = rest[:mark]
	}
	addr.Path = rest
	return addr
}

// Hostname returns Host without any trailing :port (or surrounding IPv6 brackets).
func (a Address) Hostname() string {
	if strings.HasPrefix(a.Host, "[") {
		if end := strings.IndexByte(a.Host, ']'); end >= 0 {
			return a.Host[1:end]
		}
		return a.Host
	}
	if colon := strings.LastIndexByte(a.Host, ':'); colon >= 0 {
		return a.Host[:colon]
	}
	return a.Host
}

// Port returns the port string if present, or the default port for the scheme ("443" for https, "80" otherwise).
func (a Address) Port() string {
	if strings.HasPrefix(a.Host, "[") {
		if end := strings.IndexByte(a.Host, ']'); end >= 0 {
			rest := a.Host[end+1:]
			if strings.HasPrefix(rest, ":") {
				return rest[1:]
			}
		}
	} else if colon := strings.LastIndexByte(a.Host, ':'); colon >= 0 {
		return a.Host[colon+1:]
	}
	if a.Scheme == "https" {
		return "443"
	}
	return "80"
}

// Root returns scheme://host.
func (a Address) Root() string {
	return a.Scheme + "://" + a.Host
}

// String reconstructs the URL without fragment.
func (a Address) String() string {
	if a.Query == "" {
		return a.Root() + a.Path
	}
	return a.Root() + a.Path + "?" + a.Query
}

// Join resolves reference against base URL.
func Join(base, reference string) string {
	if ParseAddress(reference).Scheme != "" {
		return reference
	}
	origin := ParseAddress(base)
	if strings.HasPrefix(reference, "//") && origin.Scheme != "" {
		return origin.Scheme + ":" + reference
	}
	if strings.HasPrefix(reference, "?") {
		path := origin.Path
		if path == "" {
			path = "/"
		}
		return origin.Root() + path + reference
	}
	if strings.HasPrefix(reference, "/") {
		return origin.Root() + reference
	}
	dir := "/"
	if idx := strings.LastIndexByte(origin.Path, '/'); idx >= 0 {
		dir = origin.Path[:idx+1]
	}
	return origin.Root() + dir + reference
}

var secretKeys = map[string]bool{
	"ID":     true,
	"ip":     true,
	"mac":    true,
	"ap_mac": true,
}

// Masked redacts sensitive query parameters (ID, ip, mac, ap_mac) for safe logging.
func Masked(raw string) string {
	target := ParseAddress(raw)
	if target.Query == "" {
		return target.String()
	}
	pairs := strings.Split(target.Query, "&")
	for i, pair := range pairs {
		if eq := strings.IndexByte(pair, '='); eq >= 0 {
			key := pair[:eq]
			if secretKeys[key] {
				pairs[i] = key + "=<masked>"
			}
		}
	}
	target.Query = strings.Join(pairs, "&")
	return target.String()
}
