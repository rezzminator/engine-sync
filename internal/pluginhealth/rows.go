package pluginhealth

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/rezzminator/engine-sync/internal/pluginlog"
)

// pluginHealthEvent is one row of the event table: a FAIL event loses data
// or leaves the plugin broken, a WARN event asks the operator to act; fix is
// what the operator does.
type pluginHealthEvent struct{ status, fix string }

// pluginHealthEvents names every error and warning event the binary writes.
// An error event missing here reads WARN; a warning event missing here is
// summed into one ok line.
var pluginHealthEvents = map[string]pluginHealthEvent{
	"plugin-log-rows-dropped":   {"FAIL", "make the log folder writable; rows held past the limit are lost"},
	"hook-lock-failed":          {"FAIL", "make {engine-sync state} writable; until then edits leave no dirty flag and mirrors go stale"},
	"hook-step-failed":          {"WARN", "the row names the failed stage's cause; run that stage by hand to repair"},
	"hook-payload-unreadable":   {"WARN", "update Claude Code; the hook could not read its payload"},
	"run-failed":                {"WARN", "the row names the cause and its fix"},
	"build-failed":              {"WARN", "run engine-sync build in the named project and repair what it names"},
	"check-failed":              {"WARN", "run engine-sync check in the named project and repair what it names"},
	"doctor-failed":             {"WARN", "run engine-sync doctor in the named project and repair what it names"},
	"log-capped":                {"WARN", "a row floods the log; find it with tail on the moved-aside .1 file"},
	"writer-record-unparseable": {"WARN", "the next write replaces the record; nothing to do unless it repeats"},
	"link-receipt-unparseable":  {"WARN", "rerun engine-sync global; it rewrites the receipt"},
	"config-warning":            {"WARN", "act on the notice the row names"},
	"config-deprecated":         {"WARN", "move the named file to the path the row names"},
	"installping-failed":        {"WARN", "the row names the cause"},
	"installping-id-replaced":   {"WARN", "nothing, unless it repeats every session"},
}

func pluginHealthLogDir(dir string) []string {
	if dir == "" {
		return []string{pluginHealthLine("WARN", "log-dir", "logging is off: neither PLUGIN_LOG_DIR nor HOME resolves", "set HOME or PLUGIN_LOG_DIR")}
	}
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return []string{pluginHealthLine("ok", "log-dir", dir+" absent: no rows yet", "")}
	case err != nil:
		return []string{pluginHealthLine("FAIL", "log-dir", "could not read "+dir+": "+err.Error(), "make "+dir+" readable")}
	case !info.IsDir():
		return []string{pluginHealthLine("FAIL", "log-dir", dir+" is not a directory", "move "+dir+" aside")}
	}
	if err := syscall.Access(dir, 2); err != nil { // 2 = W_OK
		return []string{pluginHealthLine("FAIL", "log-dir", dir+" not writable: "+err.Error(), "chmod u+w "+dir)}
	}
	return []string{pluginHealthLine("ok", "log-dir", dir+" writable", "")}
}

type pluginHealthGroup struct {
	count    int
	last     time.Time
	lastText string
}

// pluginHealthRows groups level's rows at or after since by event, the
// rotated .1 file first: errors print one line per event, warnings one per
// table event and one ok line summing the rest.
func pluginHealthRows(dir, level string, since time.Time) []string {
	sinceText := since.Format(time.RFC3339)
	if dir == "" {
		return []string{pluginHealthLine("WARN", level, "logging is off; no rows to read", "")}
	}
	groups := map[string]*pluginHealthGroup{}
	var lines []string
	// A file that cannot be read is a line of its own; the other's rows still count.
	for _, name := range []string{level + ".jsonl.1", level + ".jsonl"} {
		path := filepath.Join(dir, name)
		bad, err := pluginHealthScan(path, since, groups)
		if err != nil {
			lines = append(lines, pluginHealthLine("WARN", level, "could not read "+path+": "+err.Error(), ""))
		}
		if bad > 0 {
			lines = append(lines, pluginHealthLine("WARN", level, fmt.Sprintf("%d rows that do not parse as log rows in %s", bad, path), "inspect them; a writer outside the plugin's log module wrote them"))
		}
	}
	events := make([]string, 0, len(groups))
	for event := range groups {
		events = append(events, event)
	}
	sort.Strings(events)
	others := 0
	for _, event := range events {
		group := groups[event]
		entry, listed := pluginHealthEvents[event]
		if level == "warnings" && !listed {
			others += group.count
			continue
		}
		if !listed {
			entry = pluginHealthEvent{"WARN", "see " + level + ".jsonl"}
		}
		text := []rune(group.lastText)
		if len(text) > 200 {
			text = text[:200]
		}
		lines = append(lines, pluginHealthLine(entry.status, level, fmt.Sprintf("%d %s rows since %s, last %s: %s", group.count, event, sinceText, group.last.UTC().Format(time.RFC3339), string(text)), entry.fix))
	}
	if level == "warnings" && (others > 0 || len(lines) == 0) {
		lines = append(lines, pluginHealthLine("ok", level, fmt.Sprintf("%d other warning rows since %s", others, sinceText), ""))
	}
	if len(lines) == 0 {
		lines = append(lines, pluginHealthLine("ok", level, "no error rows since "+sinceText, ""))
	}
	return lines
}

// pluginHealthScan adds path's rows at or after since to groups and returns
// how many lines did not parse; an absent file holds no rows.
func pluginHealthScan(path string, since time.Time, groups map[string]*pluginHealthGroup) (int, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		// Opening a FIFO would block the doctor; the log module writes only regular files.
		return 0, fmt.Errorf("not a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)
	bad := 0
	for scanner.Scan() {
		var row struct{ TS, Event, Msg string }
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
			bad++
			continue
		}
		ts, err := time.Parse(time.RFC3339Nano, row.TS)
		if err != nil {
			bad++
			continue
		}
		if ts.Before(since) {
			continue
		}
		group := groups[row.Event]
		if group == nil {
			group = &pluginHealthGroup{}
			groups[row.Event] = group
		}
		group.count++
		if !ts.Before(group.last) {
			group.last, group.lastText = ts, row.Msg
		}
	}
	return bad, scanner.Err()
}

// pluginHealthLogSize flags a level file past 80% of the cap it rotates at.
func pluginHealthLogSize(dir string) []string {
	if dir == "" {
		return []string{pluginHealthLine("WARN", "log-size", "logging is off; no level file to measure", "")}
	}
	var lines []string
	for _, level := range []string{"errors", "warnings", "info"} { // debug.jsonl is a bounded ring; its size is no finding
		path := filepath.Join(dir, level+".jsonl")
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			lines = append(lines, pluginHealthLine("WARN", "log-size", "could not read "+path+": "+err.Error(), ""))
			continue
		}
		if info.Size()*5 > pluginlog.CapBytes*4 {
			lines = append(lines, pluginHealthLine("WARN", "log-size", fmt.Sprintf("%s is %d bytes, past 80%% of the %d-byte cap", path, info.Size(), pluginlog.CapBytes),
				"it moves aside at the cap; find the row flooding it with tail "+path))
		}
	}
	if len(lines) == 0 {
		lines = append(lines, pluginHealthLine("ok", "log-size", "every level file under 80% of the 20 MiB cap", ""))
	}
	return lines
}
