package alert

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"

	"supplydemand/internal/finra"
)

const (
	chartW      = 1200
	chartH      = 400
	chartLeft   = 24
	chartRight  = 150
	chartTop    = 28
	chartBottom = 64
	glyphScale  = 3
)

var (
	chartBg     = color.RGBA{0xff, 0xff, 0xff, 0xff}
	chartGrid   = color.RGBA{0xe6, 0xe8, 0xec, 0xff}
	chartAxis   = color.RGBA{0x6b, 0x72, 0x80, 0xff}
	chartLine   = color.RGBA{0x33, 0x41, 0x55, 0xff}
	chartBase   = color.RGBA{0x94, 0xa3, 0xb8, 0xff}
	chartUp     = color.RGBA{0xc0, 0x39, 0x2b, 0xff}
	chartDown   = color.RGBA{0x1e, 0x84, 0x49, 0xff}
	chartUpBand = color.RGBA{0xfd, 0xec, 0xea, 0xff}
	chartDnBand = color.RGBA{0xe8, 0xf6, 0xee, 0xff}
	chartUpTint = color.RGBA{0xf5, 0xb7, 0xb1, 0xff}
	chartDnTint = color.RGBA{0xa9, 0xdf, 0xbf, 0xff}
)

var glyphs = map[rune][7]string{
	'0': {".###.", "#...#", "#..##", "#.#.#", "##..#", "#...#", ".###."},
	'1': {"..#..", ".##..", "..#..", "..#..", "..#..", "..#..", ".###."},
	'2': {".###.", "#...#", "....#", "...#.", "..#..", ".#...", "#####"},
	'3': {"#####", "...#.", "..#..", "...#.", "....#", "#...#", ".###."},
	'4': {"...#.", "..##.", ".#.#.", "#..#.", "#####", "...#.", "...#."},
	'5': {"#####", "#....", "####.", "....#", "....#", "#...#", ".###."},
	'6': {"..##.", ".#...", "#....", "####.", "#...#", "#...#", ".###."},
	'7': {"#####", "....#", "...#.", "..#..", ".#...", ".#...", ".#..."},
	'8': {".###.", "#...#", "#...#", ".###.", "#...#", "#...#", ".###."},
	'9': {".###.", "#...#", "#...#", ".####", "....#", "...#.", ".##.."},
	'.': {".....", ".....", ".....", ".....", ".....", ".##..", ".##.."},
	'%': {"##...", "##..#", "...#.", "..#..", ".#...", "#..##", "...##"},
	'-': {".....", ".....", ".....", ".###.", ".....", ".....", "....."},
	'/': {".....", "....#", "...#.", "..#..", ".#...", "#....", "....."},
}

type canvas struct {
	img *image.RGBA
}

func (c canvas) blend(x, y int, col color.RGBA, a float64) {
	if a <= 0 || !image.Pt(x, y).In(c.img.Rect) {
		return
	}
	if a > 1 {
		a = 1
	}
	i := c.img.PixOffset(x, y)
	p := c.img.Pix[i : i+4 : i+4]
	p[0] = uint8(float64(p[0])*(1-a) + float64(col.R)*a)
	p[1] = uint8(float64(p[1])*(1-a) + float64(col.G)*a)
	p[2] = uint8(float64(p[2])*(1-a) + float64(col.B)*a)
	p[3] = 0xff
}

func (c canvas) rect(x0, y0, x1, y1 int, col color.RGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c.blend(x, y, col, 1)
		}
	}
}

func (c canvas) disc(cx, cy, r float64, col color.RGBA) {
	for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
		for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			c.blend(x, y, col, r+0.5-d)
		}
	}
}

func (c canvas) line(x0, y0, x1, y1, width float64, col color.RGBA) {
	steps := int(math.Hypot(x1-x0, y1-y0)) + 1
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		c.disc(x0+(x1-x0)*t, y0+(y1-y0)*t, width/2, col)
	}
}

func (c canvas) dashed(x0, x1, y float64, col color.RGBA) {
	for x := x0; x < x1; x += 24 {
		c.line(x, y, math.Min(x+12, x1), y, 3, col)
	}
}

func textWidth(s string) int {
	return len(s) * 6 * glyphScale
}

func (c canvas) text(x, y int, s string, col color.RGBA) {
	for _, r := range s {
		g, ok := glyphs[r]
		if ok {
			for row, line := range g {
				for colIdx, ch := range line {
					if ch == '#' {
						px, py := x+colIdx*glyphScale, y+row*glyphScale
						c.rect(px, py, px+glyphScale, py+glyphScale, col)
					}
				}
			}
		}
		x += 6 * glyphScale
	}
}

func niceStep(span float64) float64 {
	for _, s := range []float64{0.05, 0.1, 0.2, 0.25, 0.5, 1, 2, 5} {
		if span/s <= 5 {
			return s
		}
	}
	return 10
}

func bondChartPNG(points []finra.DailyYield, m bondMove) ([]byte, error) {
	if len(points) < 2 {
		return nil, fmt.Errorf("need at least 2 points, got %d", len(points))
	}
	up := m.ChangeBp > 0
	accent, band, tint := chartDown, chartDnBand, chartDnTint
	if up {
		accent, band, tint = chartUp, chartUpBand, chartUpTint
	}

	lo, hi := math.Inf(1), math.Inf(-1)
	for _, p := range points {
		lo, hi = math.Min(lo, p.YieldPct), math.Max(hi, p.YieldPct)
	}
	step := niceStep(math.Max(hi-lo, 0.1))
	lo = math.Floor(lo/step) * step
	hi = math.Ceil(hi/step) * step
	if hi-lo < step {
		hi = lo + step
	}

	c := canvas{img: image.NewRGBA(image.Rect(0, 0, chartW, chartH))}
	c.rect(0, 0, chartW, chartH, chartBg)

	plotL, plotR := float64(chartLeft), float64(chartW-chartRight)
	plotT, plotB := float64(chartTop), float64(chartH-chartBottom)
	xAt := func(i int) float64 {
		return plotL + (plotR-plotL)*float64(i)/float64(len(points)-1)
	}
	yAt := func(v float64) float64 {
		return plotB - (plotB-plotT)*(v-lo)/(hi-lo)
	}

	from, to := -1, len(points)-1
	for i, p := range points {
		if p.Date == m.From.Date {
			from = i
		}
	}
	if from >= 0 {
		pad := (plotR - plotL) / float64(len(points)-1) / 2
		c.rect(int(xAt(from)-pad), int(plotT), int(xAt(to)+pad), int(plotB), band)
	}

	for v := lo; v <= hi+step/2; v += step {
		y := yAt(v)
		c.line(plotL, y, plotR, y, 2, chartGrid)
		label := fmt.Sprintf("%.2f%%", v)
		c.text(int(plotR)+18, int(y)-7*glyphScale/2, label, chartAxis)
	}

	if from >= 0 {
		c.dashed(plotL, plotR, yAt(m.From.YieldPct), chartBase)
	}

	for i := 1; i < len(points); i++ {
		col, w := chartLine, 4.0
		if from >= 0 && i > from {
			col, w = accent, 6
		}
		c.line(xAt(i-1), yAt(points[i-1].YieldPct), xAt(i), yAt(points[i].YieldPct), w, col)
	}
	for i, p := range points {
		col := chartLine
		if from >= 0 && i >= from {
			col = accent
		}
		c.disc(xAt(i), yAt(p.YieldPct), 6, col)
	}
	if from >= 0 {
		c.disc(xAt(from), yAt(points[from].YieldPct), 11, chartBg)
		c.disc(xAt(from), yAt(points[from].YieldPct), 8, chartBase)
	}
	last := len(points) - 1
	c.disc(xAt(last), yAt(points[last].YieldPct), 16, tint)
	c.disc(xAt(last), yAt(points[last].YieldPct), 10, accent)

	labelY := int(plotB) + 22
	drawn := []int{}
	place := func(i int, col color.RGBA) {
		label := shortDate(points[i].Date)
		x := int(xAt(i)) - textWidth(label)/2
		x = max(6, min(x, chartW-chartRight-textWidth(label)/2))
		for _, d := range drawn {
			if abs(d-x) < textWidth(label)+12 {
				return
			}
		}
		drawn = append(drawn, x)
		c.text(x, labelY, label, col)
	}
	place(last, accent)
	if from >= 0 {
		place(from, chartAxis)
	}
	place(0, chartAxis)

	var buf bytes.Buffer
	if err := png.Encode(&buf, c.img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func shortDate(date string) string {
	if len(date) == 10 {
		return date[5:7] + "/" + date[8:]
	}
	return date
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
