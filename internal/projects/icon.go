package projects

import (
	"errors"
	"unicode"
	"unicode/utf8"
)

// A project's icon, shown beside its name in Agent Desk: empty (a folder),
// one of the built-in icons the web UI draws, one or two letters or digits,
// or an emoji (a short sequence, so joined and flag emoji fit).

// IconNames are the built-in icons, by the names the web UI draws them
// under (projicons.js).
var IconNames = map[string]bool{
	"folder": true, "code": true, "terminal": true, "book": true, "cap": true, "flask": true,
	"flag": true, "globe": true, "home": true, "heart": true, "music": true, "image": true,
	"chart": true, "star": true, "bolt": true, "leaf": true,
}

const (
	maxIconLetters = 2
	maxEmojiRunes  = 8
	maxIconBytes   = 32
)

var errBadIcon = errors.New("an icon is one of the built-in icons, one or two letters, or an emoji")

// CheckIcon reports whether s can be a project's icon.
func CheckIcon(s string) error {
	if s == "" || IconNames[s] {
		return nil
	}
	if len(s) > maxIconBytes || !utf8.ValidString(s) {
		return errBadIcon
	}
	runes := []rune(s)
	if isLetters(runes) || isEmoji(runes) {
		return nil
	}
	return errBadIcon
}

func isLetters(rs []rune) bool {
	if len(rs) > maxIconLetters {
		return false
	}
	for _, r := range rs {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// isEmoji: pictographs with the joiners, variation selectors, skin tones,
// keycaps (on one digit, # or *) and tags that build emoji sequences, and
// nothing else.
func isEmoji(rs []rune) bool {
	if len(rs) > maxEmojiRunes {
		return false
	}
	pictographs, keycapBase := 0, 0
	for _, r := range rs {
		switch {
		case r == 0x200D || r == 0xFE0E || r == 0xFE0F:
		case r == 0x20E3: // a keycap makes the digit before it a picture
			pictographs++
		case (r >= '0' && r <= '9') || r == '#' || r == '*':
			keycapBase++
		case r >= 0x1F3FB && r <= 0x1F3FF: // skin tones
		case r >= 0xE0020 && r <= 0xE007F: // tags, as in regional flags
		case r >= 0x1F000 && r <= 0x1FAFF, r >= 0x2600 && r <= 0x27BF, unicode.Is(unicode.So, r):
			pictographs++
		default:
			return false
		}
	}
	return pictographs > 0 && keycapBase <= 1
}
