package router

import (
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const logPage = "manager_log_conf_t.gch"

var logTextRE = regexp.MustCompile(`(?is)<textarea[^>]*\bid=['"]?Frm_LogText\b[^>]*>(.*?)</textarea>`)

// LogLevels are the names of the router's log levels 0 to 7. A level keeps
// its own messages and those of all levels before it.
var LogLevels = []string{"emergency", "alert", "critical", "error", "warning", "notice", "info", "debug"}

var lineLevelRE = regexp.MustCompile(`^\S+ \[(Emergency|Alert|Critical|Error|Warning|Notice|Info|Debug)[a-z]*\]`)

// AtLeast returns the lines that are as serious as level, or more. Lines
// without a level, such as the router's description at the top, are dropped.
func (l *Log) AtLeast(level string) ([]string, error) {
	limit := slices.Index(LogLevels, level)
	if limit < 0 {
		return nil, fmt.Errorf("unknown log level %q; use one of %s", level, strings.Join(LogLevels, ", "))
	}
	out := []string{}
	for _, line := range l.Lines {
		if m := lineLevelRE.FindStringSubmatch(line); m != nil && slices.Index(LogLevels, strings.ToLower(m[1])) <= limit {
			out = append(out, line)
		}
	}
	return out, nil
}

// Log is the router's log and its settings.
type Log struct {
	Enabled bool     `json:"enabled"`
	Level   string   `json:"level"`
	Remote  string   `json:"remote,omitempty"` // the log server that also gets the messages
	Lines   []string `json:"lines"`
}

// Log reads the log that the router has kept.
func (c *Client) Log(ctx context.Context) (*Log, error) {
	page, err := c.Page(ctx, logPage)
	if err != nil {
		return nil, err
	}
	return parseLog(page)
}

func parseLog(page string) (*Log, error) {
	v, text := pageValues(page), logTextRE.FindStringSubmatch(page)
	level, err := strconv.Atoi(v["LogLevel"])
	if text == nil || err != nil || level < 0 || level >= len(LogLevels) || (v["LogEnable"] != "0" && v["LogEnable"] != "1") {
		return nil, errors.New("the page has no log; the firmware may differ")
	}
	l := &Log{Enabled: v["LogEnable"] == "1", Level: LogLevels[level], Lines: []string{}}
	if v["ServiceEnable"] == "1" {
		l.Remote = v["ServiceIp"]
	}
	for line := range strings.Lines(html.UnescapeString(text[1])) {
		if line = strings.TrimSpace(line); line != "" {
			l.Lines = append(l.Lines, line)
		}
	}
	return l, nil
}

// SetLog turns the router's log on or off. An empty level keeps the level.
// The setting for a remote log server stays as it is.
func (c *Client) SetLog(ctx context.Context, on bool, level string) error {
	page, err := c.Page(ctx, logPage)
	if err != nil {
		return err
	}
	want, err := parseLog(page)
	if err != nil {
		return err
	}
	want.Enabled = on
	if level != "" {
		want.Level = level
	}
	n := slices.Index(LogLevels, want.Level)
	if n < 0 {
		return fmt.Errorf("unknown log level %q; use one of %s", level, strings.Join(LogLevels, ", "))
	}
	// Like the router's page, send NULL for what must not change.
	form := map[string]string{
		"IF_ACTION": "apply", "LogEnable": "0", "LogLevel": strconv.Itoa(n),
		"ServiceEnable": "0", "ServiceIp": "NULL",
	}
	if on {
		form["LogEnable"] = "1"
	}
	if want.Remote != "" {
		form["ServiceEnable"], form["ServiceIp"] = "1", want.Remote
	}
	_, sendErr := c.submit(ctx, logPage, page, form)
	if errors.Is(sendErr, ErrNotLoggedIn) {
		return sendErr
	}
	got, err := c.Log(ctx)
	if err != nil {
		return errors.Join(sendErr, fmt.Errorf("sent, but reading the result failed: %w", err))
	}
	if got.Enabled != want.Enabled || got.Level != want.Level || got.Remote != want.Remote {
		return errors.Join(sendErr, errors.New("sent, but the router's log settings are not as expected"))
	}
	return sendErr
}
