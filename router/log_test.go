package router

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type logRouter struct {
	set    map[string]string
	text   string
	ignore bool
	sent   int
}

func (l *logRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		l.sent++
		if r.PostFormValue("IF_ACTION") == "apply" && r.PostFormValue("_SESSION_TOKEN") == "42" && !l.ignore {
			for name := range l.set {
				if v := r.PostFormValue(name); v != "NULL" {
					l.set[name] = v
				}
			}
		}
	}
	fmt.Fprint(w, "<FORM NAME=fSubmit ID=fSubmit METHOD='POST' action=>\n")
	for name, v := range l.set {
		fmt.Fprint(w, field(name, v))
	}
	fmt.Fprint(w, field("IF_ACTION", ""), field("IF_ERRORSTR", "SUCC"), field("IF_ERRORPARAM", "SUCC"), "</FORM>\n",
		`<textarea id="Frm_LogText" readonly cols="85" class="textarea_1" readonly="readonly">`, l.text, "</textarea>\n",
		`<script>var session_token = "42";</script>`)
}

func logClient(t *testing.T, l *logRouter) *Client {
	t.Helper()
	s := httptest.NewServer(l)
	t.Cleanup(s.Close)
	c, err := New(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func logDefaults() map[string]string {
	return map[string]string{"LogEnable": "0", "LogLevel": "3", "ServiceIp": "0.0.0.0", "ServiceEnable": "0"}
}

func TestLog(t *testing.T) {
	set := logDefaults()
	set["LogEnable"] = "1"
	got, err := logClient(t, &logRouter{set: set, text: "\r\nfirst &lt;a&gt; &amp; b\r\n\r\nsecond\n"}).Log(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.Level != "error" || got.Remote != "" || !slices.Equal(got.Lines, []string{"first <a> & b", "second"}) {
		t.Fatalf("got %+v", got)
	}
}

func TestSetLog(t *testing.T) {
	ctx := context.Background()
	for _, remote := range []string{"", "192.0.2.9"} {
		r := &logRouter{set: logDefaults()}
		if remote != "" {
			r.set["ServiceEnable"], r.set["ServiceIp"] = "1", remote
		}
		c := logClient(t, r)
		check := func(on bool, level string) {
			t.Helper()
			got, err := c.Log(ctx)
			if err != nil || got.Enabled != on || got.Level != level || got.Remote != remote {
				t.Fatalf("got %+v, %v", got, err)
			}
		}
		if err := c.SetLog(ctx, true, "info"); err != nil {
			t.Fatal(err)
		}
		check(true, "info")
		if err := c.SetLog(ctx, false, ""); err != nil {
			t.Fatal(err)
		}
		check(false, "info")
	}
}

func TestSetLogFailures(t *testing.T) {
	ctx := context.Background()
	r := &logRouter{set: logDefaults(), ignore: true}
	c := logClient(t, r)
	if err := c.SetLog(ctx, true, "loud"); err == nil || r.sent != 0 {
		t.Fatalf("unknown level: got %v, sent %d", err, r.sent)
	}
	if err := c.SetLog(ctx, true, "info"); err == nil || !strings.Contains(err.Error(), "not as expected") {
		t.Fatalf("ignored change: got %v", err)
	}
	if _, err := parseLog("<html>another page</html>"); err == nil {
		t.Fatal("accepted a page without a log")
	}
}
