package collector

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// PrintHarnessTable writes one row per harness: its number, whether it is on,
// and what the collector found for it on this machine.
func PrintHarnessTable(w io.Writer, statuses []HarnessStatus, enabled []bool) {
	fmt.Fprintf(w, "  %2s  %-3s  %-13s %-12s %s\n", "#", "On", "Harness", "ID", "On this machine")
	for i, st := range statuses {
		box := "[ ]"
		if enabled[i] {
			box = "[x]"
		}
		fmt.Fprintf(w, "  %2d  %s  %-13s %-12s %s\n", i+1, box, st.Label, st.ID, describeFound(st))
	}
}

func describeFound(st HarnessStatus) string {
	switch {
	case st.Files > 0:
		noun := "files"
		if st.Files == 1 {
			noun = "file"
		}
		return fmt.Sprintf("%d %s, %s", st.Files, noun, formatMB(st.Bytes))
	case st.Installed:
		return "installed, no sessions yet"
	default:
		return "not found"
	}
}

func formatMB(n int64) string {
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

// RunHarnessSetup lets the user toggle harnesses from a numbered list. It writes the
// choice into sources and returns true when the user saves, or false when the user
// quits or the input ends first, in which case sources is left unchanged.
func RunHarnessSetup(in io.Reader, out io.Writer, sources *SourcesConfig, statuses []HarnessStatus) bool {
	enabled := make([]bool, len(statuses))
	for i, st := range statuses {
		enabled[i] = st.Enabled
	}
	scanner := bufio.NewScanner(in)

	fmt.Fprintln(out, "Choose which AI harnesses this machine harvests.")
	for {
		fmt.Fprintln(out)
		PrintHarnessTable(out, statuses, enabled)
		fmt.Fprintln(out)
		fmt.Fprintln(out, `Type numbers or IDs to toggle (e.g. "2 5" or "zed"), "all", "none", or "found".`)
		fmt.Fprint(out, "Press Enter to save, or type q to quit without saving: ")
		if !scanner.Scan() {
			fmt.Fprintln(out, "\nNo input; nothing saved.")
			return false
		}
		line := strings.ToLower(strings.TrimSpace(scanner.Text()))
		switch line {
		case "":
			for i, st := range statuses {
				st.SetEnabled(sources, enabled[i])
			}
			return true
		case "q", "quit", "exit":
			fmt.Fprintln(out, "Nothing saved.")
			return false
		case "all", "none", "found":
			for i, st := range statuses {
				enabled[i] = line == "all" || (line == "found" && (st.Installed || st.Files > 0))
			}
			continue
		}
		for _, tok := range strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == ',' }) {
			i, ok := harnessIndex(tok, statuses)
			if !ok {
				fmt.Fprintf(out, "Skipped %q: not a number from 1 to %d or a harness ID.\n", tok, len(statuses))
				continue
			}
			enabled[i] = !enabled[i]
		}
	}
}

func harnessIndex(tok string, statuses []HarnessStatus) (int, bool) {
	if n, err := strconv.Atoi(tok); err == nil {
		return n - 1, n >= 1 && n <= len(statuses)
	}
	for i, st := range statuses {
		if st.ID == tok {
			return i, true
		}
	}
	return 0, false
}
