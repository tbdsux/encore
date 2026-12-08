package lyrics

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	assBlock   = regexp.MustCompile(`\{[^}]*\}`)
	assKaraoke = regexp.MustCompile(`\\[kK][fo]?(\d+)`)
	assTime    = regexp.MustCompile(`^(\d+):(\d{1,2}):(\d{1,2})(?:\.(\d{1,3}))?$`)
	assBreaks  = strings.NewReplacer(`\N`, " ", `\n`, " ", `\h`, " ")
)

// ParseASS reads the Dialogue events of ASS/SSA subtitles. Karaoke tags (`{\k25}`, centiseconds
// per syllable) become tokens, so the line sweeps syllable by syllable; other override tags are
// dropped. shortcut: every Dialogue line is a lyric line, so a file with styled effect layers
// shows its lines twice; pick the karaoke style's lines when such files turn up.
func ParseASS(text string) *Lyrics {
	inEvents := false
	start, end, body, fields := 1, 2, 9, 10 // the standard Format line, when a file has none
	var lines []Line
	words := true
	for raw := range strings.Lines(text) {
		row := strings.TrimSpace(raw)
		if strings.HasPrefix(row, "[") {
			inEvents = strings.EqualFold(row, "[Events]")
			continue
		}
		key, value, _ := strings.Cut(row, ":")
		if !inEvents {
			continue
		}
		switch strings.TrimSpace(key) {
		case "Format":
			names := strings.Split(value, ",")
			fields = len(names)
			for i, name := range names {
				switch strings.TrimSpace(name) {
				case "Start":
					start = i
				case "End":
					end = i
				case "Text":
					body = i
				}
			}
		case "Dialogue":
			parts := strings.SplitN(value, ",", fields)
			if len(parts) != fields {
				continue
			}
			from, ok1 := assMs(parts[start])
			to, ok2 := assMs(parts[end])
			line, tokens := assText(parts[body], from)
			if !ok1 || !ok2 || line == "" {
				continue
			}
			words = words && len(tokens) > 0
			lines = append(lines, timedLine(0, from, max(to, from), line, tokens))
		}
	}
	if lines == nil {
		return nil
	}
	sort.SliceStable(lines, func(i, j int) bool { return *lines[i].StartMs < *lines[j].StartMs })
	for i := range lines {
		lines[i].ID = "l" + strconv.Itoa(i+1)
	}
	granularity := "line"
	if words {
		granularity = "word"
	}
	return &Lyrics{FormatVersion: 1, TimingGranularity: granularity, Lines: lines}
}

// assText strips override tags from a Dialogue text and times its karaoke syllables from start.
func assText(text string, start int64) (string, []Token) {
	text = assBreaks.Replace(text)
	var plain strings.Builder
	var tokens []Token
	at, pos := start, 0
	add := func(s string) {
		plain.WriteString(s)
		if n := len(tokens); n > 0 {
			tokens[n-1].Text += s
		}
	}
	for _, loc := range assBlock.FindAllStringIndex(text, -1) {
		add(text[pos:loc[0]])
		pos = loc[1]
		if m := assKaraoke.FindStringSubmatch(text[loc[0]:loc[1]]); m != nil {
			cs, _ := strconv.ParseInt(m[1], 10, 64)
			tokens = append(tokens, Token{StartMs: at, EndMs: at + cs*10})
			at += cs * 10
		}
	}
	add(text[pos:])
	// A \k with no text is a pause: its time is already skipped.
	sung := tokens[:0]
	for _, t := range tokens {
		if strings.TrimSpace(t.Text) != "" {
			sung = append(sung, t)
		}
	}
	return strings.Join(strings.Fields(plain.String()), " "), sung
}

// assMs reads an ASS time, `h:mm:ss.cc`.
func assMs(s string) (int64, bool) {
	m := assTime.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	h, _ := strconv.ParseInt(m[1], 10, 64)
	return h*3600000 + stampMs(m[2], m[3], m[4]), true
}
