// Package router talks to the web interface of a ZTE ZXHN F660A home router.
//
// The router has no official API. This package sends the same form posts as
// the router's own pages, so a firmware update can break it.
package router

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultURL is the router's factory address.
const DefaultURL = "http://192.168.1.1"

const maxPageSize = 4 << 20

var (
	// ErrLoginRejected means the router showed the login page again.
	// Three failures in a row lock the login for about a minute, so do not
	// retry automatically.
	ErrLoginRejected = errors.New("login rejected: wrong user name or password, or the router is locked for a minute after 3 failures")
	// ErrNotLoggedIn means a page needs a session that is missing or expired.
	ErrNotLoggedIn = errors.New("not logged in, or the session has expired")
)

var (
	loginTokenRE = regexp.MustCompile(`creatHiddenInput\("Frm_Logintoken",\s*"([^"]*)"\)`)
	checkTokenRE = regexp.MustCompile(`creatHiddenInput\("Frm_Loginchecktoken",\s*"([^"]*)"\)`)
)

// Client is a session with one router. It is not safe for concurrent use.
type Client struct {
	base *url.URL
	http *http.Client
}

// New returns a client for the router at baseURL, for example DefaultURL.
func New(baseURL string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("router URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("router URL %q must look like http://192.168.1.1", baseURL)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	return &Client{base: u, http: &http.Client{Jar: jar, Timeout: 15 * time.Second}}, nil
}

// Login opens a session. It makes exactly one attempt.
func (c *Client) Login(ctx context.Context, user, password string) error {
	page, err := c.do(ctx, http.MethodGet, "/", nil)
	if err != nil {
		return err
	}
	token, check := loginTokenRE.FindStringSubmatch(page), checkTokenRE.FindStringSubmatch(page)
	if token == nil || check == nil {
		return errors.New("this does not look like an F660A login page (tokens not found)")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(89999999))
	if err != nil {
		return err
	}
	nonce := strconv.FormatInt(n.Int64()+10000000, 10)
	page, err = c.do(ctx, http.MethodPost, "/", url.Values{
		"action":              {"login"},
		"Username":            {user},
		"Password":            {hashPassword(password, nonce)},
		"Frm_Logintoken":      {token[1]},
		"UserRandomNum":       {nonce},
		"Frm_Loginchecktoken": {check[1]},
	})
	if err != nil {
		return err
	}
	if isLoginPage(page) {
		return ErrLoginRejected
	}
	return nil
}

// Logout closes the session, so that the router frees it for other logins.
func (c *Client) Logout(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodPost, "/", url.Values{"logout": {"1"}})
	return err
}

// Page returns the HTML of a settings page such as "net_dhcp_bind_t.gch".
// A name that starts with "/" is used as the path itself.
func (c *Client) Page(ctx context.Context, name string) (string, error) {
	page, err := c.do(ctx, http.MethodGet, pagePath(name), nil)
	if err != nil {
		return "", err
	}
	if isLoginPage(page) {
		return "", ErrNotLoggedIn
	}
	return page, nil
}

func pagePath(name string) string {
	if strings.HasPrefix(name, "/") {
		return name
	}
	// The router answers 404 unless pid comes first, so url.Values.Encode,
	// which sorts the keys, cannot be used here.
	return "/getpage.gch?pid=1002&nextpage=" + url.QueryEscape(name)
}

func (c *Client) do(ctx context.Context, method, path string, form url.Values) (string, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base.String()+path, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Referer", c.base.String()+"/")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxPageSize))
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s %s: router answered %s", method, req.URL.Path, res.Status)
	}
	return string(b), nil
}

func isLoginPage(page string) bool { return checkTokenRE.MatchString(page) }

// hashPassword is what the login page's own script does. MD5 is the router's
// choice, not a safe way to store passwords.
func hashPassword(password, nonce string) string {
	sum := md5.Sum([]byte(password + nonce))
	return hex.EncodeToString(sum[:])
}
