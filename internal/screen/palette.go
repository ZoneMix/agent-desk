package screen

import (
	"fmt"
	"regexp"
	"strconv"
)

// Rex's HTML capture names palette colours as var(--vt-palette-N). The
// vt capture with extra_palette carries the palette itself as OSC 4
// sequences, so a palette read from there gives the real colours of the
// user's Rex theme. Missing entries fall back to the standard xterm palette.
type Palette map[int]string

var (
	osc4       = regexp.MustCompile(`\x1b\]4;(\d{1,3});rgb:([0-9a-fA-F]{2,4})/([0-9a-fA-F]{2,4})/([0-9a-fA-F]{2,4})`)
	paletteVar = regexp.MustCompile(`^var\(--vt-palette-(\d{1,3})\)$`)
)

func channel(hex string) int {
	v, _ := strconv.ParseUint(hex[:2], 16, 8) // two hex digits always parse; the regexp checked them
	return int(v)
}

// ParsePalette reads OSC 4 palette entries from a vt capture.
func ParsePalette(vt string) Palette {
	p := Palette{}
	for _, m := range osc4.FindAllStringSubmatch(vt, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil || n > 255 {
			continue
		}
		p[n] = fmt.Sprintf("rgb(%d, %d, %d)", channel(m[2]), channel(m[3]), channel(m[4]))
	}
	return p
}

// xterm is the standard 256-colour palette, used for any entry Rex left out.
func xterm(n int) string {
	base := [16][3]int{{0, 0, 0}, {205, 0, 0}, {0, 205, 0}, {205, 205, 0}, {0, 0, 238}, {205, 0, 205}, {0, 205, 205}, {229, 229, 229},
		{127, 127, 127}, {255, 0, 0}, {0, 255, 0}, {255, 255, 0}, {92, 92, 255}, {255, 0, 255}, {0, 255, 255}, {255, 255, 255}}
	switch {
	case n < 16:
		c := base[n]
		return fmt.Sprintf("rgb(%d, %d, %d)", c[0], c[1], c[2])
	case n < 232:
		level := func(v int) int {
			if v == 0 {
				return 0
			}
			return 55 + v*40
		}
		i := n - 16
		return fmt.Sprintf("rgb(%d, %d, %d)", level(i/36), level(i/6%6), level(i%6))
	default:
		g := 8 + (n-232)*10
		return fmt.Sprintf("rgb(%d, %d, %d)", g, g, g)
	}
}

// resolve turns a CSS colour from the capture into rgb(...), or "".
func (p Palette) resolve(v string) string {
	if cssColor.MatchString(v) {
		return v
	}
	m := paletteVar.FindStringSubmatch(v)
	if m == nil {
		return ""
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n > 255 {
		return ""
	}
	return p.Color(n)
}

// Color is palette entry n as rgb(...).
func (p Palette) Color(n int) string {
	if c, ok := p[n]; ok {
		return c
	}
	return xterm(n)
}
