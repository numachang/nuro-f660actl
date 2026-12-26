package router

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// The router's pages carry their data as calls such as
//
//	Transfer_meaning('IPAddr0','192\x2e168\x2e1\x2e10');
//
// and send it back through one hidden form called fSubmit.
var (
	transferRE     = regexp.MustCompile(`Transfer_meaning\('([^']*)','((?:[^'\\]|\\.)*)'\)`)
	submitFormRE   = regexp.MustCompile(`(?is)<form[^>]*\bname=['"]?fSubmit\b.*?</form>`)
	hiddenInputRE  = regexp.MustCompile(`(?i)<input[^>]*type=['"]?hidden['"]?[^>]*>`)
	inputNameRE    = regexp.MustCompile(`(?i)\bname=['"]?([A-Za-z0-9_]+)`)
	sessionTokenRE = regexp.MustCompile(`var session_token\s*=\s*"([^"]*)"`)
)

// pageValues returns the data of a page. The router first writes empty
// defaults and then the real values, so the last one wins.
func pageValues(page string) map[string]string {
	v := map[string]string{}
	for _, m := range transferRE.FindAllStringSubmatch(page, -1) {
		v[m[1]] = unescapeJS(m[2])
	}
	return v
}

// pageError reports the first failure that a page mentions.
func pageError(page string) error {
	param := ""
	for _, m := range transferRE.FindAllStringSubmatch(page, -1) {
		switch value := unescapeJS(m[2]); m[1] {
		case "IF_ERRORSTR":
			if value != "" && value != "SUCC" {
				param = value
			}
		case "IF_ERRORPARAM":
			if param != "" {
				return fmt.Errorf("router refused the request: %s (%s)", param, value)
			}
		}
	}
	if param != "" {
		return fmt.Errorf("router refused the request: %s", param)
	}
	return nil
}

// submitForm rebuilds what a browser would send for the page's fSubmit form.
func submitForm(page string) (url.Values, error) {
	form := submitFormRE.FindString(page)
	token := sessionTokenRE.FindStringSubmatch(page)
	if form == "" || token == nil {
		return nil, fmt.Errorf("the page has no form to submit; the firmware may differ")
	}
	values, out := pageValues(page), url.Values{}
	for _, input := range hiddenInputRE.FindAllString(form, -1) {
		if m := inputNameRE.FindStringSubmatch(input); m != nil {
			out.Set(m[1], values[m[1]])
		}
	}
	out.Set("_SESSION_TOKEN", token[1])
	return out, nil
}

// unescapeJS decodes the escapes that the router uses inside '...' strings.
func unescapeJS(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		if s[i] == 'x' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 2
				continue
			}
		}
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
