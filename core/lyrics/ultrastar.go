package lyrics

import (
	"regexp"
	"strconv"
	"strings"
)

var ultraStarBPM = regexp.MustCompile(`(?m)^#BPM:`)

// IsUltraStar reports whether text is an UltraStar song file.
func IsUltraStar(text string) bool { return ultraStarBPM.MatchString(text) }

// Pitch is a song's reference melody for scoring (pitch.schema.json).
type Pitch struct {
	SampleIntervalMs int        `json:"sampleIntervalMs"`
	VocalRangeMidi   VocalRange `json:"vocalRangeMidi"`
	Notes            []Note     `json:"notes"`
}

// VocalRange is the lowest and highest note of a melody.
type VocalRange struct {
	MinMidi int `json:"minMidi"`
	MaxMidi int `json:"maxMidi"`
}

// Note is one target note of a melody.
type Note struct {
	StartMs  int64  `json:"startMs"`
	EndMs    int64  `json:"endMs"`
	MidiNote int    `json:"midiNote"`
	Singer   string `json:"singer"`
	Golden   bool   `json:"isGoldenNote,omitempty"`
}

// ParseUltraStar reads an UltraStar .txt song: its #KEY:value header (keys upper-cased), its
// notes as lyrics, a token per note, so a line sweeps note by note, and the pitches of its sung
// notes, to score against. In duets (P1/P2) singer B sings in the bottom lane. Lyrics and pitch
// are nil when there are no notes.
// shortcut: #RELATIVE files (beats counted from each line break) are read as absolute.
func ParseUltraStar(text string) (map[string]string, *Lyrics, *Pitch) {
	header := map[string]string{}
	var lines []Line
	var tokens []Token
	var notes []Note
	singer, lane := "A", 0
	bpm, gap := 0.0, 0.0
	ms := func(beat string) int64 {
		b, _ := strconv.ParseFloat(beat, 64)
		return int64(gap + b*60000/(bpm*4)) // UltraStar beats are quarter beats
	}
	flush := func() {
		if len(tokens) > 0 {
			tokens[len(tokens)-1].Text = strings.TrimRight(tokens[len(tokens)-1].Text, " ")
			var text strings.Builder
			for _, t := range tokens {
				text.WriteString(t.Text)
			}
			line := timedLine(len(lines), tokens[0].StartMs, tokens[len(tokens)-1].EndMs,
				strings.Join(strings.Fields(text.String()), " "), tokens)
			line.Singer, line.Lane = singer, lane
			lines = append(lines, line)
		}
		tokens = nil
	}
	for raw := range strings.Lines(text) {
		row := strings.TrimRight(raw, "\r\n")
		if row == "" {
			continue
		}
		switch row[0] {
		case '#':
			key, value, _ := strings.Cut(row[1:], ":")
			key, value = strings.ToUpper(strings.TrimSpace(key)), strings.TrimSpace(value)
			header[key] = value
			n, _ := strconv.ParseFloat(strings.ReplaceAll(value, ",", "."), 64) // "300,5" in older files
			switch key {
			case "BPM":
				bpm = n
			case "GAP":
				gap = n
			}
		case ':', '*', 'F', 'R', 'G': // normal, golden, freestyle, rap and golden rap notes
			fields := strings.SplitN(strings.TrimLeft(row[1:], " "), " ", 4)
			if len(fields) < 4 || bpm <= 0 {
				continue
			}
			length, _ := strconv.ParseFloat(fields[1], 64)
			word := strings.ReplaceAll(fields[3], "~", "")
			if n := len(tokens); n > 0 && strings.HasPrefix(word, " ") && !strings.HasSuffix(tokens[n-1].Text, " ") {
				tokens[n-1].Text += " "
			}
			start := ms(fields[0])
			end := start + int64(length*60000/(bpm*4))
			// Freestyle and rap notes are spoken, not sung on pitch. Pitch 0 is middle C.
			if tone, err := strconv.Atoi(fields[2]); err == nil && (row[0] == ':' || row[0] == '*') {
				notes = append(notes, Note{start, end, min(127, max(0, 60+tone)), singer, row[0] == '*'})
			}
			if word = strings.TrimLeft(word, " "); word == "" {
				if n := len(tokens); n > 0 { // a "~" note holds the syllable before it
					tokens[n-1].EndMs = end
				}
				continue
			}
			tokens = append(tokens, Token{Text: word, StartMs: start, EndMs: end})
		case '-':
			flush()
		case 'P':
			flush()
			switch strings.TrimSpace(row[1:]) {
			case "1":
				singer, lane = "A", 0
			case "2":
				singer, lane = "B", 1
			default:
				singer, lane = "both", 0
			}
		case 'E':
			flush()
			return header, ultraStarLyrics(lines), ultraStarPitch(notes)
		}
	}
	flush()
	return header, ultraStarLyrics(lines), ultraStarPitch(notes)
}

func ultraStarLyrics(lines []Line) *Lyrics {
	if lines == nil {
		return nil
	}
	return &Lyrics{FormatVersion: 1, TimingGranularity: "word", Lines: lines}
}

func ultraStarPitch(notes []Note) *Pitch {
	if notes == nil {
		return nil
	}
	r := VocalRange{MinMidi: 127}
	for _, n := range notes {
		r.MinMidi, r.MaxMidi = min(r.MinMidi, n.MidiNote), max(r.MaxMidi, n.MidiNote)
	}
	// The interval paces rawContour frames, which UltraStar notes have none of.
	return &Pitch{SampleIntervalMs: 20, VocalRangeMidi: r, Notes: notes}
}
