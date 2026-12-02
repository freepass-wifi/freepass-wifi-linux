package portal

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	ConsentPage = "auth_issue.php"
	WelcomeMark = "wireless.do"
)

// TargetSSIDs lists the Starbucks KT Wi-Fi SSIDs handled by this tool.
var TargetSSIDs = []string{"KT_starbucks", "KT_starbucks_Secure"}

// IsTargetSSID reports whether ssid is one of the supported Starbucks KT SSIDs.
func IsTargetSSID(ssid string) bool {
	for _, target := range TargetSSIDs {
		if ssid == target {
			return true
		}
	}
	return false
}

// Config configures portal probing and authentication timeouts.
type Config struct {
	ProbeURL    string
	PortalHost  string
	PortalPath  string
	OpenWait    time.Duration
	RetryWindow time.Duration
	PollStep    time.Duration
}

// DefaultConfig returns production settings for KT_starbucks.
func DefaultConfig() Config {
	return Config{
		ProbeURL:    DefaultProbeURL,
		PortalHost:  DefaultPortalHost,
		PortalPath:  DefaultPortalPath,
		OpenWait:    30 * time.Second,
		RetryWindow: 10 * time.Second,
		PollStep:    500 * time.Millisecond,
	}
}

// Outcome describes the result of a portal authentication attempt.
type Outcome struct {
	OK   bool
	Text string
}

var (
	formRe       = regexp.MustCompile(`(?is)<form\b([^>]*)>(.*?)</form>`)
	actionRe     = regexp.MustCompile(`(?i)\baction\s*=\s*["']([^"']*)["']`)
	inputTagRe   = regexp.MustCompile(`(?i)<input\b[^>]*>`)
	attrNameRe   = regexp.MustCompile(`(?i)\bname\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	attrValueRe  = regexp.MustCompile(`(?i)\bvalue\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	dataBlockRe  = regexp.MustCompile(`(?s)data:\s*\{(.*?)\}\s*,\s*url:`)
	dataPairRe   = regexp.MustCompile(`'(\w+)'\s*:\s*('[^']*'|"[^"]*"|[^,\n\}]+)`)
	resultCodeRe = regexp.MustCompile(`"result_cd"\s*:\s*"(\w+)"`)
)

// HiddenForm extracts the first <form action="..."> and its <input name="..." value="..."> fields.
func HiddenForm(text string) (action string, fields Fields, ok bool) {
	formMatch := formRe.FindStringSubmatch(text)
	if formMatch == nil {
		return "", nil, false
	}
	actionMatch := actionRe.FindStringSubmatch(formMatch[1])
	if actionMatch == nil {
		return "", nil, false
	}
	for _, tag := range inputTagRe.FindAllString(formMatch[2], -1) {
		nameMatch := attrNameRe.FindStringSubmatch(tag)
		if nameMatch == nil {
			continue
		}
		name := nameMatch[1]
		if name == "" {
			name = nameMatch[2]
		}
		if name == "" {
			continue
		}
		val := ""
		if valMatch := attrValueRe.FindStringSubmatch(tag); valMatch != nil {
			val = valMatch[1]
			if val == "" {
				val = valMatch[2]
			}
		}
		Assign(&fields, name, val)
	}
	return actionMatch[1], fields, true
}

// ConsentFields extracts the AJAX payload fields from the KT consent page JS block.
func ConsentFields(text string) (Fields, error) {
	blockMatch := dataBlockRe.FindStringSubmatch(text)
	if blockMatch == nil {
		return nil, ErrUnrecognized
	}
	var fields Fields
	for _, m := range dataPairRe.FindAllStringSubmatch(blockMatch[1], -1) {
		val := strings.TrimSpace(m[2])
		if val == "device" {
			Assign(&fields, m[1], "pc")
		} else if len(val) > 1 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
			Assign(&fields, m[1], val[1:len(val)-1])
		} else {
			return nil, ErrUnrecognized
		}
	}
	return fields, nil
}

// Online reports whether a probe response indicates unrestricted internet access.
func Online(resp Response) bool {
	return resp.Status == 200 && strings.Contains(resp.Text(), "Success")
}

func branchLinkRegex(portalHost string) *regexp.Regexp {
	escaped := regexp.QuoteMeta(portalHost)
	return regexp.MustCompile(`["'](http://` + escaped + `/webauth/redirection\w*\.php[^"']*)["']`)
}

// Authenticate walks the KT_starbucks captive portal flow starting from entry URL.
func Authenticate(session *Session, entry string) (Outcome, error) {
	return AuthenticateContext(context.Background(), session, entry)
}

// AuthenticateContext walks the KT_starbucks captive portal flow starting from entry URL, respecting ctx.
func AuthenticateContext(ctx context.Context, session *Session, entry string) (Outcome, error) {
	entryResp, err := session.RequestContext(ctx, entry, nil, "", false)
	if err != nil {
		return Outcome{}, err
	}
	branchMatch := branchLinkRegex(session.PortalHost).FindStringSubmatch(entryResp.Text())
	if branchMatch == nil {
		return Outcome{}, ErrUnrecognized
	}
	branch := branchMatch[1]

	branchResp, err := session.RequestContext(ctx, branch, nil, entry, false)
	if err != nil {
		return Outcome{}, err
	}
	branchText := branchResp.Text()
	action, formFields, ok := HiddenForm(branchText)
	if !ok {
		if strings.Contains(branchText, WelcomeMark) {
			return Outcome{OK: true, Text: "already authorized"}, nil
		}
		return Outcome{}, ErrUnrecognized
	}

	page := Join(branch, action)
	consentPageResp, err := session.RequestContext(ctx, page, formFields, branch, false)
	if err != nil {
		return Outcome{}, err
	}
	consent, err := ConsentFields(consentPageResp.Text())
	if err != nil {
		return Outcome{}, err
	}
	if flag, _ := Lookup(consent, "firstflag"); flag != "starbucks" {
		return Outcome{}, ErrUnrecognized
	}
	ssidVal, _ := Lookup(consent, "ssid")
	secureID, _ := Lookup(consent, "secure_id")
	if strings.Contains(strings.ToLower(ssidVal), "secure") && secureID == "" {
		return Outcome{}, ErrUnrecognized
	}

	sent := Outcome{OK: true, Text: "authorized"}
	reply, err := session.RequestContext(ctx, Join(page, ConsentPage), consent, page, true)
	if err != nil {
		var netErr *NetworkError
		if errors.As(err, &netErr) && ctx.Err() == nil {
			session.Trace("no response to consent request")
			return sent, nil
		}
		return Outcome{}, err
	}

	code := "unreadable"
	if m := resultCodeRe.FindStringSubmatch(reply.Text()); m != nil {
		code = m[1]
	}
	if code != "0000" {
		return Outcome{OK: false, Text: fmt.Sprintf("consent rejected (%s)", code)}, nil
	}
	return sent, nil
}

// ProbeOnline checks whether the interface can reach the probe URL without captive interception.
func ProbeOnline(cfg Config, iface string) bool {
	return ProbeOnlineContext(context.Background(), cfg, iface)
}

// ProbeOnlineContext checks whether the interface can reach the probe URL without captive interception.
func ProbeOnlineContext(ctx context.Context, cfg Config, iface string) bool {
	s := NewSession(iface, nil)
	s.PortalHost = cfg.PortalHost
	s.PortalPath = cfg.PortalPath
	resp, err := s.RequestContext(ctx, cfg.ProbeURL, nil, "", false)
	return err == nil && Online(resp)
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func awaitOpen(ctx context.Context, cfg Config, iface string, claimed func() bool) (time.Duration, bool) {
	started := time.Now()
	for ctx.Err() == nil && time.Since(started) < cfg.OpenWait && claimed() {
		if ProbeOnlineContext(ctx, cfg, iface) {
			return time.Since(started), true
		}
		if !sleepContext(ctx, cfg.PollStep) {
			return 0, false
		}
	}
	return 0, false
}

// Process runs a single probe-and-authenticate cycle on iface.
func Process(cfg Config, iface string, trace func(string), claimed func() bool) (Outcome, error) {
	return ProcessContext(context.Background(), cfg, iface, trace, claimed)
}

// ProcessContext runs a single probe-and-authenticate cycle on iface, respecting ctx cancellation.
func ProcessContext(ctx context.Context, cfg Config, iface string, trace func(string), claimed func() bool) (Outcome, error) {
	s := NewSession(iface, trace)
	s.PortalHost = cfg.PortalHost
	s.PortalPath = cfg.PortalPath

	reply, err := s.RequestContext(ctx, cfg.ProbeURL, nil, "", false)
	if err != nil {
		return Outcome{}, err
	}
	if Online(reply) {
		return Outcome{OK: true, Text: "already online"}, nil
	}
	locations := reply.Header("Location")
	if len(locations) == 0 {
		return Outcome{}, ErrUnrecognized
	}

	outcome, err := AuthenticateContext(ctx, s, Join(cfg.ProbeURL, locations[0]))
	if err != nil || !outcome.OK {
		return outcome, err
	}

	waited, opened := awaitOpen(ctx, cfg, iface, claimed)
	if !opened {
		if ctx.Err() != nil {
			return Outcome{OK: false, Text: "cancelled"}, ctx.Err()
		}
		if !claimed() {
			return Outcome{OK: false, Text: "network changed"}, nil
		}
		return Outcome{OK: false, Text: "authorized but still offline"}, nil
	}
	trace(fmt.Sprintf("online after %.1fs", waited.Seconds()))
	return outcome, nil
}

// Handle retries transient network errors within cfg.RetryWindow and logs traces.
func Handle(cfg Config, iface string, logFn func(string), claimed func() bool, openBrowser func(string)) Outcome {
	return HandleContext(context.Background(), cfg, iface, logFn, claimed, openBrowser)
}

// HandleContext retries transient network errors within cfg.RetryWindow, logs traces, and stops on ctx cancellation.
func HandleContext(ctx context.Context, cfg Config, iface string, logFn func(string), claimed func() bool, openBrowser func(string)) Outcome {
	started := time.Now()
	var trace []string
	var outcome Outcome

	for {
		if ctx.Err() != nil {
			outcome = Outcome{OK: false, Text: "cancelled"}
			break
		}
		trace = nil
		var err error
		outcome, err = ProcessContext(ctx, cfg, iface, func(line string) {
			trace = append(trace, line)
		}, claimed)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			outcome = Outcome{OK: false, Text: "cancelled"}
			break
		}
		var netErr *NetworkError
		if errors.As(err, &netErr) {
			trace = append(trace, "failed: "+netErr.Reason)
			outcome = Outcome{OK: false, Text: "network unreachable"}
			if time.Since(started) < cfg.RetryWindow && claimed() {
				if !sleepContext(ctx, 1*time.Second) {
					outcome = Outcome{OK: false, Text: "cancelled"}
					break
				}
				continue
			}
			break
		}
		outcome = Outcome{OK: false, Text: "unrecognized portal"}
		break
	}

	for _, line := range trace {
		logFn("  " + line)
	}
	logFn(fmt.Sprintf("%s (%.1fs)", outcome.Text, time.Since(started).Seconds()))

	if ctx.Err() != nil || !claimed() {
		return outcome
	}
	if !outcome.OK && !ProbeOnlineContext(ctx, cfg, iface) {
		if openBrowser != nil {
			openBrowser(cfg.ProbeURL)
			logFn("opened portal in browser")
		}
		return outcome
	}
	if !outcome.OK {
		logFn("online anyway")
	}
	return outcome
}
