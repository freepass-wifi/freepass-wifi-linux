package portal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMaskedURL(t *testing.T) {
	raw := "http://first.wifi.olleh.com/webauth/index.html?ip=10.0.0.5&mac=aa:bb:cc:dd:ee:ff&ssid=KT_starbucks&ap_mac=11:22:33:44:55:66&ID=secret123"
	got := Masked(raw)
	for _, secret := range []string{"10.0.0.5", "aa:bb:cc:dd:ee:ff", "11:22:33:44:55:66", "secret123"} {
		if strings.Contains(got, secret) {
			t.Fatalf("Masked(%q) leaked secret %q: %q", raw, secret, got)
		}
	}
	if !strings.Contains(got, "ssid=KT_starbucks") {
		t.Fatalf("Masked(%q) should preserve non-secret params, got %q", raw, got)
	}
}

func TestQuotePlusAndURLEncode(t *testing.T) {
	fields := Fields{
		{Key: "firstflag", Value: "starbucks"},
		{Key: "note", Value: "hello world+test"},
	}
	got := URLEncode(fields)
	want := "firstflag=starbucks&note=hello+world%2Btest"
	if got != want {
		t.Fatalf("URLEncode() = %q, want %q", got, want)
	}
}

func TestHiddenFormAndConsentFields(t *testing.T) {
	html := `<html><body>
	<form method="post" action="/starbucks/index_kr.html">
	  <input type="hidden" name="ip" value="10.0.0.1">
	  <input type="hidden" name="ssid" value="kt_starbucks">
	</form></body></html>`

	action, fields, ok := HiddenForm(html)
	if !ok || action != "/starbucks/index_kr.html" {
		t.Fatalf("HiddenForm failed: ok=%v action=%q", ok, action)
	}
	if v, _ := Lookup(fields, "ip"); v != "10.0.0.1" {
		t.Fatalf("expected ip=10.0.0.1, got %q", v)
	}

	consentHTML := `<script>
	$.ajax({
		type: 'POST',
		data: {
			'firstflag': 'starbucks',
			'branchflag': '',
			'lang': 'ko',
			'devicecode': device,
			'ip': '10.0.0.1',
			'secure_id': '',
			'ssid': 'kt_starbucks',
			'mac': 'aa:bb:cc:dd:ee:ff',
			'apmodel': 'KT-AP',
			'apmac': '11:22:33:44:55:66'
		},
		url: '/starbucks/auth_issue.php'
	});
	</script>`

	cf, err := ConsentFields(consentHTML)
	if err != nil {
		t.Fatalf("ConsentFields error: %v", err)
	}
	if v, _ := Lookup(cf, "devicecode"); v != "pc" {
		t.Fatalf("expected devicecode=pc, got %q", v)
	}
	if v, _ := Lookup(cf, "firstflag"); v != "starbucks" {
		t.Fatalf("expected firstflag=starbucks, got %q", v)
	}
}

func TestMockPortalFlowSuccess(t *testing.T) {
	var authorized atomic.Bool
	var srvURL string

	mux := http.NewServeMux()
	mux.HandleFunc("/hotspot-detect.html", func(w http.ResponseWriter, r *http.Request) {
		if authorized.Load() {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<HTML><HEAD><TITLE>Success</TITLE></HEAD><BODY>Success</BODY></HTML>"))
			return
		}
		http.Redirect(w, r, srvURL+"/webauth/index.html?ip=10.0.0.2&mac=aa:bb&ssid=KT_starbucks&ap_mac=11:22", http.StatusFound)
	})
	mux.HandleFunc("/webauth/index.html", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `<script>location.href="%s/webauth/redirection.php?ip=10.0.0.2&ssid=KT_starbucks";</script>`, srvURL)
	})
	mux.HandleFunc("/webauth/redirection.php", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "sess123", Path: "/"})
		_, _ = w.Write([]byte(`
		<script>
		document.cookie = "mac=aa:bb; path=/";
		document.cookie = "firstflag=starbucks; path=/";
		</script>
		<form action="/starbucks/index_kr.html" method="post">
			<input type="hidden" name="ip" value="10.0.0.2">
			<input type="hidden" name="ssid" value="kt_starbucks">
		</form>`))
	})
	mux.HandleFunc("/starbucks/index_kr.html", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Cookie"), "PHPSESSID=sess123") ||
			!strings.Contains(r.Header.Get("Cookie"), "firstflag=starbucks") {
			http.Error(w, "missing cookies", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`<script>
		$.ajax({
			data: {
				'firstflag': 'starbucks',
				'lang': 'ko',
				'devicecode': device,
				'ip': '10.0.0.2',
				'secure_id': '',
				'ssid': 'kt_starbucks',
				'mac': 'aa:bb'
			},
			url: 'auth_issue.php'
		});
		</script>`))
	})
	mux.HandleFunc("/starbucks/auth_issue.php", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Requested-With") != "XMLHttpRequest" {
			http.Error(w, "missing ajax header", http.StatusBadRequest)
			return
		}
		if err := r.ParseForm(); err != nil || r.FormValue("devicecode") != "pc" {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		authorized.Store(true)
		_, _ = w.Write([]byte(`{"result_cd":"0000"}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL

	host := strings.TrimPrefix(srvURL, "http://")
	cfg := Config{
		ProbeURL:    srvURL + "/hotspot-detect.html",
		PortalHost:  host,
		PortalPath:  "/starbucks/",
		OpenWait:    3 * time.Second,
		RetryWindow: 2 * time.Second,
		PollStep:    50 * time.Millisecond,
	}

	var logs []string
	outcome := Handle(cfg, "", func(line string) { logs = append(logs, line) }, func() bool { return true }, nil)
	if !outcome.OK || outcome.Text != "authorized" {
		t.Fatalf("expected authorized outcome, got %+v, logs=%v", outcome, logs)
	}
	joined := strings.Join(logs, "\n")
	if strings.Contains(joined, "10.0.0.2") || strings.Contains(joined, "aa:bb") {
		t.Fatalf("logs leaked masked parameters:\n%s", joined)
	}
}

func TestMockPortalRejected(t *testing.T) {
	var srvURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/hotspot-detect.html", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srvURL+"/webauth/index.html", http.StatusFound)
	})
	mux.HandleFunc("/webauth/index.html", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `<script>location.href="%s/webauth/redirection.php";</script>`, srvURL)
	})
	mux.HandleFunc("/webauth/redirection.php", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<form action="/starbucks/index_kr.html"><input type="hidden" name="ip" value="1.2.3.4"></form>`))
	})
	mux.HandleFunc("/starbucks/index_kr.html", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`data: { 'firstflag': 'starbucks', 'ssid': 'kt_starbucks' }, url: 'auth_issue.php'`))
	})
	mux.HandleFunc("/starbucks/auth_issue.php", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"result_cd":"3001"}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL

	cfg := Config{
		ProbeURL:    srvURL + "/hotspot-detect.html",
		PortalHost:  strings.TrimPrefix(srvURL, "http://"),
		PortalPath:  "/starbucks/",
		OpenWait:    1 * time.Second,
		RetryWindow: 1 * time.Second,
		PollStep:    50 * time.Millisecond,
	}

	var browserOpened bool
	outcome := Handle(cfg, "", func(string) {}, func() bool { return true }, func(string) {
		browserOpened = true
	})
	if outcome.OK || outcome.Text != "consent rejected (3001)" {
		t.Fatalf("expected consent rejected (3001), got %+v", outcome)
	}
	if !browserOpened {
		t.Fatalf("expected fallback browser open on failure")
	}
}

func TestAddressAndJoin(t *testing.T) {
	a := ParseAddress("https://[::1]:8443/path?x=1")
	if a.Hostname() != "::1" || a.Port() != "8443" {
		t.Fatalf("unexpected IPv6 parse: host=%q port=%q", a.Hostname(), a.Port())
	}
	b := ParseAddress("https://example.com/path")
	if b.Port() != "443" {
		t.Fatalf("expected default https port 443, got %q", b.Port())
	}
	if got := Join("http://host/a/b", "?x=1"); got != "http://host/a/b?x=1" {
		t.Fatalf("Join query-only failed: got %q", got)
	}
	if got := Join("https://host/a", "//cdn.example/x.js"); got != "https://cdn.example/x.js" {
		t.Fatalf("Join protocol-relative failed: got %q", got)
	}
}

func TestReadResponseEdgeCases(t *testing.T) {
	chunked := "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nhello\r\n6\r\n world\r\n0\r\n\r\n"
	resp, err := readResponse(strings.NewReader(chunked))
	if err != nil || resp.Text() != "hello world" {
		t.Fatalf("chunked readResponse failed: resp=%+v err=%v", resp, err)
	}

	eofResp := "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\neof-body"
	resp, err = readResponse(strings.NewReader(eofResp))
	if err != nil || resp.Text() != "eof-body" {
		t.Fatalf("EOF readResponse failed: resp=%+v err=%v", resp, err)
	}

	if _, err := readResponse(strings.NewReader("INVALID\r\n\r\n")); err == nil {
		t.Fatalf("expected BadStatusLine error")
	}

	oversized := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n", maxBodyBytes+1)
	_, err = readResponse(strings.NewReader(oversized))
	var netErr *NetworkError
	if !errors.As(err, &netErr) || netErr.Reason != "ResponseTooLarge" {
		t.Fatalf("expected ResponseTooLarge, got %v", err)
	}
}

func TestApplyResponseCookies(t *testing.T) {
	var cookies Fields
	resp := Response{
		Headers: Fields{
			{Key: "Set-Cookie", Value: "a=1; Path=/"},
			{Key: "Set-Cookie", Value: "=ignored"},
			{Key: "Set-Cookie", Value: "b=2; Path=/"},
			{Key: "Set-Cookie", Value: "a=deleted; Max-Age=0"},
		},
		Body: []byte(`<script>document.cookie = 'c=3; path=/';</script>`),
	}
	applyResponseCookies(&cookies, resp)
	if _, ok := Lookup(cookies, "a"); ok {
		t.Fatalf("expected cookie 'a' to be deleted on Max-Age=0")
	}
	if _, ok := Lookup(cookies, ""); ok {
		t.Fatalf("expected empty cookie key to be ignored")
	}
	if v, ok := Lookup(cookies, "b"); !ok || v != "2" {
		t.Fatalf("expected b=2, got %q (%v)", v, ok)
	}
	if v, ok := Lookup(cookies, "c"); !ok || v != "3" {
		t.Fatalf("expected single-quoted document.cookie c=3, got %q (%v)", v, ok)
	}
}

func TestHandleContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var browserOpened bool
	outcome := HandleContext(ctx, DefaultConfig(), "", func(string) {}, func() bool { return true }, func(string) {
		browserOpened = true
	})
	if outcome.OK || outcome.Text != "cancelled" {
		t.Fatalf("expected cancelled outcome, got %+v", outcome)
	}
	if browserOpened {
		t.Fatalf("did not expect browser to open when cancelled")
	}
}

func TestHiddenFormAttributeOrderAndCommaInConsent(t *testing.T) {
	html := `<form method="post" action='/webauth/auth.php'>
		<input type="hidden" value="val1" id="f1" name="k1">
		<input name='k2' type="hidden" value='val2'>
		<input name="k3" type="hidden">
	</form>`
	action, fields, ok := HiddenForm(html)
	if !ok || action != "/webauth/auth.php" {
		t.Fatalf("HiddenForm failed: ok=%v action=%q", ok, action)
	}
	if v, _ := Lookup(fields, "k1"); v != "val1" {
		t.Fatalf("expected k1=val1, got %q", v)
	}
	if v, _ := Lookup(fields, "k2"); v != "val2" {
		t.Fatalf("expected k2=val2, got %q", v)
	}
	if v, found := Lookup(fields, "k3"); !found || v != "" {
		t.Fatalf("expected k3='', got %q (%v)", v, found)
	}

	js := `$.ajax({ data: { 'firstflag': 'starbucks', 'note': 'hello, world', 'dev': device }, url: 'auth_issue.php' });`
	consent, err := ConsentFields(js)
	if err != nil {
		t.Fatalf("ConsentFields failed: %v", err)
	}
	if v, _ := Lookup(consent, "note"); v != "hello, world" {
		t.Fatalf("expected comma-containing value preserved, got %q", v)
	}
	if v, _ := Lookup(consent, "dev"); v != "pc" {
		t.Fatalf("expected device -> pc, got %q", v)
	}
}
