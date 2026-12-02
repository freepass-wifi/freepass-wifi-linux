package portal

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultProbeURL   = "http://captive.apple.com/hotspot-detect.html"
	DefaultPortalHost = "first.wifi.olleh.com"
	DefaultPortalPath = "/starbucks/"
	DefaultUserAgent  = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	httpTimeout   = 8 * time.Second
	lookupTimeout = 4 * time.Second
	maxBodyBytes  = 4 << 20 // 4 MiB cap on HTTP response bodies
)

var (
	// ErrUnrecognized indicates an unexpected portal response or disallowed URL target.
	ErrUnrecognized = errors.New("unrecognized portal")

	docCookieRe = regexp.MustCompile(`document\.cookie\s*=\s*["']([^=;"']+)=([^;"']*)`)
)

// NetworkError represents a transport, DNS, timeout, or malformed HTTP error.
type NetworkError struct {
	Reason string
}

func (e *NetworkError) Error() string {
	return e.Reason
}

// Response holds a parsed HTTP/1.1 response.
type Response struct {
	Status  int
	Headers Fields
	Body    []byte
}

// Header returns all values for the named header (case-insensitive).
func (r Response) Header(name string) []string {
	var vals []string
	lower := strings.ToLower(name)
	for _, h := range r.Headers {
		if strings.ToLower(h.Key) == lower {
			vals = append(vals, h.Value)
		}
	}
	return vals
}

// Text returns Body decoded as string.
func (r Response) Text() string {
	return string(r.Body)
}

// Session maintains cookies and request count across a captive portal flow.
type Session struct {
	Interface  string
	PortalHost string
	PortalPath string
	UserAgent  string
	Trace      func(string)
	Cookies    Fields
	Count      int
}

// NewSession creates a Session bound to the given network interface (optional in tests).
func NewSession(iface string, trace func(string)) *Session {
	if trace == nil {
		trace = func(string) {}
	}
	return &Session{
		Interface:  iface,
		PortalHost: DefaultPortalHost,
		PortalPath: DefaultPortalPath,
		UserAgent:  DefaultUserAgent,
		Trace:      trace,
	}
}

func (s *Session) inPortal(rawURL string) bool {
	target := ParseAddress(rawURL)
	return target.Scheme == "http" &&
		strings.EqualFold(target.Hostname(), s.portalHostname()) &&
		strings.HasPrefix(target.Path, s.PortalPath)
}

func (s *Session) portalHostname() string {
	return ParseAddress("http://" + s.PortalHost).Hostname()
}

func stripCRLF(v string) string {
	v = strings.ReplaceAll(v, "\r", "")
	return strings.ReplaceAll(v, "\n", "")
}

// Request sends an HTTP/1.1 GET or POST bound to s.Interface.
func (s *Session) Request(rawURL string, data Fields, referer string, scripted bool) (Response, error) {
	return s.RequestContext(context.Background(), rawURL, data, referer, scripted)
}

// RequestContext sends an HTTP/1.1 GET or POST bound to s.Interface, respecting ctx cancellation.
func (s *Session) RequestContext(ctx context.Context, rawURL string, data Fields, referer string, scripted bool) (Response, error) {
	target := ParseAddress(rawURL)
	if target.Scheme != "http" || (data != nil && !s.inPortal(rawURL)) {
		return Response{}, ErrUnrecognized
	}
	onPortal := strings.EqualFold(target.Hostname(), s.portalHostname())

	headers := Fields{
		{Key: "User-Agent", Value: stripCRLF(s.UserAgent)},
		{Key: "Accept-Language", Value: "ko-KR,ko;q=0.9"},
		{Key: "Connection", Value: "close"},
	}
	if referer != "" {
		headers = append(headers, Field{Key: "Referer", Value: stripCRLF(referer)})
	}
	if onPortal && len(s.Cookies) > 0 {
		cookieParts := make([]string, 0, len(s.Cookies))
		for _, c := range s.Cookies {
			if c.Key == "" {
				continue
			}
			cookieParts = append(cookieParts, stripCRLF(c.Key)+"="+stripCRLF(c.Value))
		}
		if len(cookieParts) > 0 {
			headers = append(headers, Field{Key: "Cookie", Value: strings.Join(cookieParts, "; ")})
		}
	}
	if data != nil {
		headers = append(headers, Field{Key: "Content-Type", Value: "application/x-www-form-urlencoded"})
	}
	if scripted {
		Assign(&headers, "Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		headers = append(headers,
			Field{Key: "Origin", Value: stripCRLF(target.Root())},
			Field{Key: "X-Requested-With", Value: "XMLHttpRequest"},
			Field{Key: "Accept", Value: "*/*"},
		)
	}

	method := "GET"
	var body string
	if data != nil {
		method = "POST"
		body = URLEncode(data)
	}
	path := target.Path
	if path == "" {
		path = "/"
	}
	if target.Query != "" {
		path += "?" + target.Query
	}
	if strings.ContainsAny(path, "\r\n") || strings.ContainsAny(target.Host, "\r\n") {
		return Response{}, ErrUnrecognized
	}

	lines := []string{
		fmt.Sprintf("%s %s HTTP/1.1", method, path),
		fmt.Sprintf("Host: %s", target.Host),
		"Accept-Encoding: identity",
	}
	if data != nil {
		lines = append(lines, fmt.Sprintf("Content-Length: %d", len(body)))
	}
	for _, h := range headers {
		lines = append(lines, h.Key+": "+h.Value)
	}
	rawReq := strings.Join(lines, "\r\n") + "\r\n\r\n" + body

	conn, err := s.dialBound(ctx, target.Hostname(), target.Port())
	if err != nil {
		return Response{}, err
	}
	defer conn.Close()

	// Cancel in-flight socket I/O if ctx is cancelled.
	stopWatch := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
	})
	defer stopWatch()

	_ = conn.SetDeadline(time.Now().Add(httpTimeout))
	if _, err := io.WriteString(conn, rawReq); err != nil {
		return Response{}, &NetworkError{Reason: err.Error()}
	}

	resp, err := readResponse(conn)
	if err != nil {
		return Response{}, err
	}

	if onPortal {
		applyResponseCookies(&s.Cookies, resp)
	}

	s.Count++
	s.Trace(fmt.Sprintf("%02d %s %s -> %d %dB", s.Count, method, Masked(rawURL), resp.Status, len(resp.Body)))
	return resp, nil
}

func applyResponseCookies(cookies *Fields, resp Response) {
	for _, line := range resp.Header("Set-Cookie") {
		segments := strings.Split(line, ";")
		parts := strings.SplitN(segments[0], "=", 2)
		key := strings.TrimSpace(parts[0])
		if key == "" {
			continue
		}
		val := ""
		if len(parts) == 2 {
			val = strings.TrimSpace(parts[1])
		}
		expired := false
		for _, attr := range segments[1:] {
			kv := strings.SplitN(strings.TrimSpace(attr), "=", 2)
			if strings.EqualFold(strings.TrimSpace(kv[0]), "max-age") && len(kv) == 2 {
				if age, err := strconv.Atoi(strings.TrimSpace(kv[1])); err == nil && age <= 0 {
					expired = true
					break
				}
			}
		}
		if expired {
			Delete(cookies, key)
		} else {
			Assign(cookies, key, val)
		}
	}
	for _, m := range docCookieRe.FindAllStringSubmatch(resp.Text(), -1) {
		key := strings.TrimSpace(m[1])
		if key != "" {
			Assign(cookies, key, m[2])
		}
	}
}

func (s *Session) dialBound(ctx context.Context, host, port string) (net.Conn, error) {
	dialer := &net.Dialer{
		Timeout: httpTimeout,
	}
	if s.Interface != "" {
		configureInterfaceDialer(dialer, s.Interface, s.Trace)
	}

	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			ips = []net.IP{ip4}
		}
	}
	if len(ips) == 0 {
		lookupCtx, cancel := context.WithTimeout(ctx, lookupTimeout)
		defer cancel()

		resolver := net.DefaultResolver
		if s.Interface != "" {
			// Bind DNS queries to the target interface as well so captive DNS resolves properly.
			resolver = &net.Resolver{
				PreferGo: true,
				Dial: func(dialCtx context.Context, network, address string) (net.Conn, error) {
					return dialer.DialContext(dialCtx, network, address)
				},
			}
		}
		var err error
		ips, err = resolver.LookupIP(lookupCtx, "ip4", host)
		if err != nil || len(ips) == 0 {
			if err == nil {
				err = errors.New("no IPv4 address found")
			}
			return nil, &NetworkError{Reason: fmt.Sprintf("lookup failed for %s: %v", host, err)}
		}
	}

	var lastErr error
	for _, ip := range ips {
		addr := net.JoinHostPort(ip.String(), port)
		conn, err := dialer.DialContext(ctx, "tcp4", addr)
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, &NetworkError{Reason: lastErr.Error()}
}

func firstInterfaceIPv4(ifaceName string) net.IP {
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return nil
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok {
			if ip4 := ipNet.IP.To4(); ip4 != nil {
				return ip4
			}
		}
	}
	return nil
}

func readResponse(r io.Reader) (Response, error) {
	br := bufio.NewReaderSize(r, 65536)
	var resp Response

	statusLine, err := readHTTPLine(br)
	if err != nil {
		return resp, &NetworkError{Reason: err.Error()}
	}
	parts := strings.SplitN(statusLine, " ", 3)
	if len(parts) < 2 || !strings.HasPrefix(parts[0], "HTTP/") {
		return resp, &NetworkError{Reason: "BadStatusLine"}
	}
	status, err := strconv.Atoi(parts[1])
	if err != nil {
		return resp, &NetworkError{Reason: "BadStatusLine"}
	}
	resp.Status = status

	for {
		line, err := readHTTPLine(br)
		if err != nil {
			return resp, &NetworkError{Reason: err.Error()}
		}
		if line == "" {
			break
		}
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		resp.Headers = append(resp.Headers, Field{
			Key:   line[:colon],
			Value: strings.TrimSpace(line[colon+1:]),
		})
	}

	isChunked := false
	for _, te := range resp.Header("Transfer-Encoding") {
		if strings.Contains(strings.ToLower(te), "chunked") {
			isChunked = true
			break
		}
	}

	if isChunked {
		var body bytes.Buffer
		for {
			sizeLine, err := readHTTPLine(br)
			if err != nil {
				return resp, &NetworkError{Reason: "IncompleteRead"}
			}
			semi := strings.SplitN(sizeLine, ";", 2)[0]
			size, err := strconv.ParseInt(strings.TrimSpace(semi), 16, 64)
			if err != nil || size < 0 {
				return resp, &NetworkError{Reason: "IncompleteRead"}
			}
			if size == 0 {
				break
			}
			if size > maxBodyBytes || int64(body.Len())+size > maxBodyBytes {
				return resp, &NetworkError{Reason: "ResponseTooLarge"}
			}
			chunk := make([]byte, size)
			if _, err := io.ReadFull(br, chunk); err != nil {
				return resp, &NetworkError{Reason: "IncompleteRead"}
			}
			body.Write(chunk)
			if _, err := readHTTPLine(br); err != nil {
				return resp, &NetworkError{Reason: "IncompleteRead"}
			}
		}
		resp.Body = body.Bytes()
	} else if clVals := resp.Header("Content-Length"); len(clVals) > 0 {
		length, err := strconv.Atoi(clVals[0])
		if err == nil && length >= 0 {
			if length > maxBodyBytes {
				return resp, &NetworkError{Reason: "ResponseTooLarge"}
			}
			body := make([]byte, length)
			if _, err := io.ReadFull(br, body); err != nil {
				return resp, &NetworkError{Reason: "IncompleteRead"}
			}
			resp.Body = body
			return resp, nil
		}
		body, err := readBodyLimited(br)
		if err != nil {
			return resp, err
		}
		resp.Body = body
	} else {
		body, err := readBodyLimited(br)
		if err != nil {
			return resp, err
		}
		resp.Body = body
	}

	return resp, nil
}

func readBodyLimited(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxBodyBytes+1))
	if err != nil {
		return nil, &NetworkError{Reason: err.Error()}
	}
	if len(body) > maxBodyBytes {
		return nil, &NetworkError{Reason: "ResponseTooLarge"}
	}
	return body, nil
}

func readHTTPLine(br *bufio.Reader) (string, error) {
	line, err := br.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimSuffix(line, "\n")
	line = strings.TrimSuffix(line, "\r")
	return line, nil
}
