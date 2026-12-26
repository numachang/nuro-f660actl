package router

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

const loginPage = `<script>creatHiddenInput("Frm_Logintoken", "7"), creatHiddenInput("Frm_Loginchecktoken","123456");</script>`

// fakeRouter accepts admin / secret and counts login attempts.
func fakeRouter(t *testing.T, attempts *int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			*attempts++
			ok := r.FormValue("action") == "login" && r.FormValue("Username") == "admin" &&
				r.FormValue("Password") == hashPassword("secret", r.FormValue("UserRandomNum")) &&
				r.FormValue("Frm_Logintoken") == "7" && r.FormValue("Frm_Loginchecktoken") == "123456"
			if ok {
				http.SetCookie(w, &http.Cookie{Name: "SID", Value: "s", Path: "/"})
				http.Redirect(w, r, "/start.ghtml", http.StatusFound)
				return
			}
		}
		fmt.Fprint(w, loginPage)
	})
	mux.HandleFunc("/start.ghtml", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>start</html>") })
	mux.HandleFunc("/getpage.gch", func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("SID"); err != nil {
			fmt.Fprint(w, loginPage)
			return
		}
		fmt.Fprint(w, "page:"+r.URL.Query().Get("nextpage"))
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func TestLoginAndPage(t *testing.T) {
	var attempts int
	c, err := New(fakeRouter(t, &attempts).URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := c.Page(ctx, "x.gch"); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("page before login: got %v, want ErrNotLoggedIn", err)
	}
	if err := c.Login(ctx, "admin", "secret"); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Page(ctx, "x.gch"); err != nil || got != "page:x.gch" {
		t.Fatalf("page after login: got %q, %v", got, err)
	}
}

func TestLoginRejectedTriesOnce(t *testing.T) {
	var attempts int
	c, _ := New(fakeRouter(t, &attempts).URL)
	if err := c.Login(context.Background(), "admin", "wrong"); !errors.Is(err, ErrLoginRejected) {
		t.Fatalf("got %v, want ErrLoginRejected", err)
	}
	if attempts != 1 {
		t.Fatalf("tried %d times, want 1: the router locks after 3 failures", attempts)
	}
}

func TestHashPassword(t *testing.T) {
	// echo -n "secret12345678" | md5sum
	if got, want := hashPassword("secret", "12345678"), "7ee080c6739056454793b9864669d85f"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestPagePathKeepsPidFirst(t *testing.T) {
	if got, want := pagePath("a_t.gch"), "/getpage.gch?pid=1002&nextpage=a_t.gch"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestNewRejectsBadURL(t *testing.T) {
	for _, u := range []string{"192.168.1.1", "ftp://192.168.1.1", ""} {
		if _, err := New(u); err == nil {
			t.Errorf("New(%q) accepted a bad URL", u)
		}
	}
}
