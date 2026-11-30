// p2render draws Photonicat 2 screen templates the way the firmware does —
// the same fonts, the same placement rules, the same SVG icons — so a layout
// can be checked on a PC before it is loaded onto the device.
//
// The drawing code mirrors the firmware rule for rule (text baseline, unit
// placement, ticker overflow, bar frames, top bar, footer), but it is an
// independent program: it never builds or imports the firmware. The folder
// holding the firmware's assets/ is an argument, and only the font and SVG
// files in it are read.
//
// Usage:
//
//	p2render -root <folder with assets/> -config <config.json> \
//	         -data a.json,b.json -out <dir> [-scale 3] [-time 20:28]
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/ajstarks/svgo"
	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Panel geometry, as the firmware's PCAT2_* constants define it.
const (
	LCDW, LCDH = 172, 320
	TOPBARH    = 32
	FOOTERH    = 22
	MIDH       = LCDH - TOPBARH - FOOTERH // the template's own canvas: 172x266
	LMARGIN    = 8
	RMARGIN    = 7
	TMARGIN    = 10

	hbarRadius      = 5
	barInset        = 1
	barFrameAAScale = 2
	scrollGapPx     = 24
	batteryRadius   = 3
)

// Colours the firmware hard-codes for its own chrome and its fallbacks.
var (
	pcatYellow = color.RGBA{255, 229, 0, 255}
	pcatWhite  = color.RGBA{255, 255, 255, 255}
	pcatRed    = color.RGBA{226, 72, 38, 255}
	pcatGrey   = color.RGBA{98, 116, 130, 255}
	pcatGreen  = color.RGBA{70, 235, 145, 255}
	pcatBlack  = color.RGBA{0, 0, 0, 255}
)

// ---------------------------------------------------------------------------
// Config: the same JSON shape the firmware's Config / DisplayElement read.
// ---------------------------------------------------------------------------

type Position struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type Size struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type GraphConfig struct {
	GraphType     string `json:"graph_type"`
	TimeFrameMins int    `json:"time_frame_mins"`
}

// Element carries exactly the JSON fields of the firmware's DisplayElement,
// so the unknown-field check below is derived from it and cannot drift.
type Element struct {
	Type               string       `json:"type"`
	Label              string       `json:"label"`
	Position           Position     `json:"position"`
	Font               string       `json:"font,omitempty"`
	Color              []int        `json:"color,omitempty"`
	Units              string       `json:"units,omitempty"`
	DataKey            string       `json:"data_key,omitempty"`
	LabelDataKey       string       `json:"label_data_key,omitempty"`
	UnitsFont          string       `json:"units_font,omitempty"`
	UnitsDy            int          `json:"units_dy,omitempty"`
	UnitsBelow         int          `json:"units_below,omitempty"`
	IconPath           string       `json:"icon_path,omitempty"`
	Enable             int          `json:"enable,omitempty"`
	Size               *Size        `json:"size,omitempty"`
	Size2              *Size        `json:"_size,omitempty"`
	GraphConfig        *GraphConfig `json:"graph_config,omitempty"`
	AnchorAfterDataKey string       `json:"anchor_after_data_key,omitempty"`
	AnchorFont         string       `json:"anchor_font,omitempty"`
	AnchorGap          int          `json:"anchor_gap,omitempty"`
	Align              string       `json:"align,omitempty"`
}

// box is the element's size: "size", else "_size", else unset.
func (el Element) box() Size {
	if el.Size != nil {
		return *el.Size
	}
	if el.Size2 != nil {
		return *el.Size2
	}
	return Size{}
}

type Template struct {
	Elements map[string][]Element `json:"elements"`
	BgColor  []int                `json:"bg_color,omitempty"`
}

type Config struct {
	DisplayTemplate Template `json:"display_template"`
	PingSite0       string   `json:"ping_site0"`
	PingSite1       string   `json:"ping_site1"`
	PingType0       string   `json:"ping_type0"`
	PingType1       string   `json:"ping_type1"`
}

// ---------------------------------------------------------------------------
// Fonts: the firmware's name → (file, size) table.
// ---------------------------------------------------------------------------

type fontConfig struct {
	path string
	size float64
}

type cachedFace struct {
	face   font.Face
	height int
}

var (
	fonts     map[string]fontConfig
	faceCache = map[string]cachedFace{}
)

func buildFontTable(root string) map[string]fontConfig {
	orbitron := func(weight string, size float64) fontConfig {
		return fontConfig{filepath.Join(root, "assets", "fonts", "Orbitron-"+weight+".ttf"), size}
	}
	return map[string]fontConfig{
		"clock":     orbitron("Medium", 20),
		"clockBold": orbitron("ExtraBold", 17),
		"reg":       orbitron("ExtraBold", 18),
		"big":       orbitron("ExtraBold", 25),
		"unit":      orbitron("Medium", 15),
		"tiny":      orbitron("Regular", 12),
		"micro":     orbitron("Regular", 10),
		"thin":      orbitron("Regular", 18),
		"huge":      orbitron("ExtraBold", 34),
		"gigantic":  orbitron("ExtraBold", 48),
		"colossal":  orbitron("ExtraBold", 62),
		"unit_cjk":  {filepath.Join(root, "assets", "fonts", "NotoSansMonoCJK-VF.ttf.ttc"), 15},
	}
}

// getFace is getFontFace: 72 DPI, so a font's point size is its pixel size.
func getFace(name string) (font.Face, int, error) {
	if c, ok := faceCache[name]; ok {
		return c.face, c.height, nil
	}
	cfg, ok := fonts[name]
	if !ok {
		return nil, 0, fmt.Errorf("font %q is not in the firmware's table", name)
	}
	raw, err := os.ReadFile(cfg.path)
	if err != nil {
		return nil, 0, err
	}
	var f *opentype.Font
	if strings.HasSuffix(cfg.path, ".ttc") {
		col, err := opentype.ParseCollection(raw)
		if err != nil {
			return nil, 0, err
		}
		if f, err = col.Font(0); err != nil {
			return nil, 0, err
		}
	} else if f, err = opentype.Parse(raw); err != nil {
		return nil, 0, err
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: cfg.size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, 0, err
	}
	m := face.Metrics()
	h := m.Ascent.Round() + m.Descent.Round()
	faceCache[name] = cachedFace{face, h}
	return face, h, nil
}

// faceForText is getFontFaceForText: a value containing Chinese characters is
// drawn with the CJK font named after the requested one — and only "unit"
// has such a variant, so any other size makes the element disappear.
func faceForText(base, text string) (font.Face, int, error) {
	for _, r := range text {
		if unicode.In(r, unicode.Han) {
			return getFace(base + "_cjk")
		}
	}
	return getFace(base)
}

func printFontTable() {
	names := make([]string, 0, len(fonts))
	for name := range fonts {
		names = append(names, name)
	}
	sort.Strings(names)
	fmt.Println("font      size  ascent  descent  line")
	for _, name := range names {
		face, h, err := getFace(name)
		if err != nil {
			fmt.Printf("%-9s  %5.0f  ERROR %v\n", name, fonts[name].size, err)
			continue
		}
		m := face.Metrics()
		fmt.Printf("%-9s  %5.0f  %6d  %7d  %4d\n", name, fonts[name].size, m.Ascent.Round(), m.Descent.Round(), h)
	}
	fmt.Println()
}

// ---------------------------------------------------------------------------
// Low-level drawing, ported from the firmware's draw.go.
// ---------------------------------------------------------------------------

func hex(c color.RGBA) string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }

func measure(face font.Face, s string) int { return font.MeasureString(face, s).Round() }

// rgb is the element's [R,G,B] colour; the firmware falls back to white.
func rgb(c []int) (color.RGBA, bool) {
	if len(c) >= 3 {
		return color.RGBA{uint8(c[0]), uint8(c[1]), uint8(c[2]), 255}, true
	}
	return pcatWhite, false
}

// drawText is drawText: (posX, posY) is the top-left of the line box, so the
// baseline sits ascent pixels below posY. It returns the right and bottom edge.
func drawText(img *image.RGBA, text string, posX, posY int, face font.Face, clr color.Color, center bool) (int, int) {
	if img == nil || img.Bounds().Empty() {
		return posX, posY
	}
	d := &font.Drawer{Dst: img, Src: image.NewUniform(clr), Face: face}
	m := face.Metrics()
	textWidth := d.MeasureString(text).Round()
	textHeight := (m.Ascent + m.Descent).Round()
	x := posX
	if center {
		x = posX - textWidth/2
	}
	y := posY + m.Ascent.Round()
	b := img.Bounds()
	if x+textWidth < b.Min.X || x > b.Max.X {
		return posX, posY
	}
	if y < b.Min.Y-m.Descent.Round() || y-m.Ascent.Round() > b.Max.Y {
		return posX, posY
	}
	d.Dot = fixed.P(x, y)
	drawStringComposed(d, text)
	return x + textWidth, y - m.Ascent.Round() + textHeight
}

// ± is missing from every Orbitron weight, so the firmware composes it from
// the face's own "+" and "-" instead of letting a tofu box through.
const plusMinus = '±'

func drawStringComposed(d *font.Drawer, s string) {
	if _, ok := d.Face.GlyphAdvance(plusMinus); ok || !strings.ContainsRune(s, plusMinus) {
		d.DrawString(s)
		return
	}
	for i, part := range strings.Split(s, string(plusMinus)) {
		if i > 0 {
			drawPlusMinus(d)
		}
		d.DrawString(part)
	}
}

func drawPlusMinus(d *font.Drawer) {
	dot := d.Dot
	advance := font.MeasureString(d.Face, string(plusMinus))
	plus, _ := font.BoundString(d.Face, "+")
	bar, _ := font.BoundString(d.Face, "-")
	barDy := -bar.Max.Y
	plusDy := bar.Min.Y + barDy - (bar.Max.Y-bar.Min.Y)*3/4 - plus.Max.Y
	plusDx := (advance-(plus.Max.X-plus.Min.X))/2 - plus.Min.X
	barDx := plus.Min.X + plusDx - bar.Min.X
	d.Dot = fixed.Point26_6{X: dot.X + plusDx, Y: dot.Y + plusDy}
	d.DrawString("+")
	d.Dot = fixed.Point26_6{X: dot.X + barDx, Y: dot.Y + barDy}
	d.DrawString("-")
	d.Dot = fixed.Point26_6{X: dot.X + advance, Y: dot.Y}
}

// drawVerticalText stacks the label's letters in a column (the "vtext" type).
func drawVerticalText(frame *image.RGBA, text string, x, y, charW, lineH int, face font.Face, clr color.Color) {
	d := &font.Drawer{Face: face}
	cy := y
	for _, r := range text {
		s := string(r)
		w := d.MeasureString(s).Round()
		drawText(frame, s, x+(charW-w)/2, cy, face, clr, false)
		cy += lineH
	}
}

// drawTicker is drawScrollingText frozen at the start of its loop: the value
// is clipped to the width it was given, so an overflow shows up as a cut.
func drawTicker(frame *image.RGBA, text string, x, y, avail int, face font.Face, clr color.RGBA, textW int) image.Rectangle {
	m := face.Metrics()
	ascent := m.Ascent.Round()
	regionH := ascent + m.Descent.Round()
	if regionH <= 0 {
		regionH = 1
	}
	region := image.NewRGBA(image.Rect(0, 0, avail, regionH))
	d := &font.Drawer{Dst: region, Src: image.NewUniform(clr), Face: face}
	d.Dot = fixed.P(0, ascent)
	drawStringComposed(d, text)
	d.Dot = fixed.P(textW+scrollGapPx, ascent)
	drawStringComposed(d, text)
	draw.Draw(frame, image.Rect(x, y, x+avail, y+regionH), region, image.Point{}, draw.Over)
	return image.Rect(x, y, x+avail, y+regionH)
}

func drawTextAtBaseline(img *image.RGBA, text string, x, baseline int, face font.Face, clr color.Color) {
	if img == nil || text == "" {
		return
	}
	d := &font.Drawer{Dst: img, Src: image.NewUniform(clr), Face: face, Dot: fixed.P(x, baseline)}
	drawStringComposed(d, text)
}

// drawTextWithAura centres text on (cx, cy) with a 1px outline (bar labels).
func drawTextWithAura(img *image.RGBA, text string, cx, cy int, face font.Face, fg, aura color.Color) {
	if img == nil || text == "" {
		return
	}
	d := &font.Drawer{Face: face}
	tw := d.MeasureString(text).Round()
	m := face.Metrics()
	ascent, descent := m.Ascent.Round(), m.Descent.Round()
	x := cx - tw/2
	baseline := cy - (ascent+descent)/2 + ascent
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			if dx == 0 && dy == 0 {
				continue
			}
			drawTextAtBaseline(img, text, x+dx, baseline+dy, face, aura)
		}
	}
	drawTextAtBaseline(img, text, x, baseline, face, fg)
}

// ---- SVG rasterizing ----

var iconCache = map[string]*image.RGBA{}

func readSVG(path string) (*oksvg.SvgIcon, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return oksvg.ReadIconStream(bytes.NewReader(raw))
}

func rasterizeIcon(icon *oksvg.SvgIcon, destW, destH, aaScale int) *image.RGBA {
	if destW < 1 {
		destW = 1
	}
	if destH < 1 {
		destH = 1
	}
	bigW, bigH := destW*aaScale, destH*aaScale
	rgba := image.NewRGBA(image.Rect(0, 0, bigW, bigH))
	icon.SetTarget(0, 0, float64(bigW), float64(bigH))
	scanner := rasterx.NewScannerGV(bigW, bigH, rgba, rgba.Bounds())
	dasher := rasterx.NewDasher(bigW, bigH, scanner)
	icon.Draw(dasher, 1.0)
	if aaScale == 1 {
		return rgba
	}
	return downscaleBox(rgba, destW, destH)
}

// renderSvgAA rasterizes SVG at aaScale× then box-filters back down.
func renderSvgAA(svgData []byte, aaScale int) (*image.RGBA, error) {
	if aaScale < 1 {
		aaScale = 1
	}
	icon, err := oksvg.ReadIconStream(bytes.NewReader(svgData))
	if err != nil {
		return nil, err
	}
	w, h := int(icon.ViewBox.W), int(icon.ViewBox.H)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid viewBox %dx%d", w, h)
	}
	return rasterizeIcon(icon, w, h, aaScale), nil
}

func downscaleBox(src *image.RGBA, destW, destH int) *image.RGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	if destW <= 0 || destH <= 0 || srcW <= 0 || srcH <= 0 {
		return image.NewRGBA(image.Rect(0, 0, destW, destH))
	}
	out := image.NewRGBA(image.Rect(0, 0, destW, destH))
	for dy := 0; dy < destH; dy++ {
		y0 := dy * srcH / destH
		y1 := (dy + 1) * srcH / destH
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for dx := 0; dx < destW; dx++ {
			x0 := dx * srcW / destW
			x1 := (dx + 1) * srcW / destW
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var rSum, gSum, bSum, aSum, n uint32
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					off := src.PixOffset(sb.Min.X+x, sb.Min.Y+y)
					rSum += uint32(src.Pix[off+0])
					gSum += uint32(src.Pix[off+1])
					bSum += uint32(src.Pix[off+2])
					aSum += uint32(src.Pix[off+3])
					n++
				}
			}
			if n == 0 {
				n = 1
			}
			off := out.PixOffset(dx, dy)
			out.Pix[off+0] = uint8(rSum / n)
			out.Pix[off+1] = uint8(gSum / n)
			out.Pix[off+2] = uint8(bSum / n)
			out.Pix[off+3] = uint8(aSum / n)
		}
	}
	return out
}

// loadIcon is loadImage for an .svg asset: rasterized once at its viewBox size.
func loadIcon(path string) (*image.RGBA, error) {
	if img, ok := iconCache[path]; ok {
		return img, nil
	}
	icon, err := readSVG(path)
	if err != nil {
		return nil, err
	}
	w, h := int(icon.ViewBox.W), int(icon.ViewBox.H)
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("%s: invalid viewBox", path)
	}
	img := rasterizeIcon(icon, w, h, barFrameAAScale)
	iconCache[path] = img
	return img, nil
}

// tintIcon is tintIconImage: brightness is measured against the stock icon
// yellow, so dark detail inside an icon stays dark and edges keep their ramp.
func tintIcon(src *image.RGBA, clr color.RGBA) *image.RGBA {
	const refLuma = 211.0
	dst := image.NewRGBA(src.Bounds())
	for i := 0; i+3 < len(src.Pix); i += 4 {
		a := src.Pix[i+3]
		if a == 0 {
			continue
		}
		luma := 0.299*float64(src.Pix[i]) + 0.587*float64(src.Pix[i+1]) + 0.114*float64(src.Pix[i+2])
		f := luma / refLuma
		if f > 1 {
			f = 1
		}
		dst.Pix[i+0] = uint8(float64(clr.R)*f + 0.5)
		dst.Pix[i+1] = uint8(float64(clr.G)*f + 0.5)
		dst.Pix[i+2] = uint8(float64(clr.B)*f + 0.5)
		dst.Pix[i+3] = a
	}
	return dst
}

var svgTintCache = map[string]*image.RGBA{}

// drawSVGTinted is drawSVGTinted: a size of 0 in either dimension means the
// viewBox's own size. A tint recolours the icon; nil keeps its own colours.
func drawSVGTinted(frame *image.RGBA, path string, x0, y0, targetW, targetH int, tint *color.RGBA) error {
	key := fmt.Sprintf("%s|%d|%d", path, targetW, targetH)
	if tint != nil {
		key += fmt.Sprintf("|%02x%02x%02x", tint.R, tint.G, tint.B)
	}
	if img, ok := svgTintCache[key]; ok {
		return blit(frame, img, x0, y0)
	}
	icon, err := readSVG(path)
	if err != nil {
		return err
	}
	if targetW == 0 {
		targetW = int(icon.ViewBox.W)
	}
	if targetH == 0 {
		targetH = int(icon.ViewBox.H)
	}
	if targetW < 1 || targetH < 1 {
		return fmt.Errorf("invalid target %dx%d", targetW, targetH)
	}
	img := rasterizeIcon(icon, targetW, targetH, barFrameAAScale)
	if tint != nil {
		img = tintIcon(img, *tint)
	}
	svgTintCache[key] = img
	return blit(frame, img, x0, y0)
}

// blit is copyImageToImageAt: negative coordinates draw nothing at all.
func blit(frame, img *image.RGBA, x0, y0 int) error {
	if frame == nil || img == nil {
		return fmt.Errorf("nil image provided")
	}
	if x0 < 0 || y0 < 0 {
		return fmt.Errorf("x, y is negative: %d,%d", x0, y0)
	}
	r := image.Rect(x0, y0, x0+img.Bounds().Dx(), y0+img.Bounds().Dy())
	draw.Draw(frame, r, img, img.Bounds().Min, draw.Over)
	return nil
}

// ---- bar charts ----

func clampBarRadius(radius, h int) int {
	if radius < 0 {
		radius = 0
	}
	if h > 0 && radius > h/2 {
		radius = h / 2
	}
	return radius
}

func roundedRectSVG(w, h int, radius int, style string) (*image.RGBA, error) {
	var buf bytes.Buffer
	c := svg.New(&buf)
	c.Start(w, h)
	c.Roundrect(0, 0, w-1, h-1, radius, radius, style)
	c.End()
	return renderSvgAA(buf.Bytes(), barFrameAAScale)
}

// composeBarChart is composeBarChart: a frame filled with the screen
// background, the fills clipped to the rounded interior, the grey stroke
// painted last on top.
func composeBarChart(w, h, radius int, bg color.RGBA, paintFills func(layer *image.RGBA, inset, innerW, innerH, innerR int)) *image.RGBA {
	radius = clampBarRadius(radius, h)
	inset := barInset
	innerW := w - 2*inset
	innerH := h - 2*inset
	innerR := radius - inset
	if innerR < 0 {
		innerR = 0
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	base, err := roundedRectSVG(w, h, radius, "fill:"+hex(bg)+";stroke:"+hex(pcatGrey)+";stroke-width:1")
	if err != nil {
		return img
	}
	draw.Draw(img, img.Bounds(), base, image.Point{}, draw.Src)
	if paintFills != nil && innerW > 0 && innerH > 0 {
		layer := image.NewRGBA(image.Rect(0, 0, w, h))
		paintFills(layer, inset, innerW, innerH, innerR)
		iw, ih := innerW-1, innerH-1
		var buf bytes.Buffer
		c := svg.New(&buf)
		c.Start(w, h)
		c.Roundrect(inset, inset, iw, ih, innerR, innerR, "fill:#FFFFFF")
		c.End()
		mask, err := renderSvgAA(buf.Bytes(), barFrameAAScale)
		if err == nil {
			applyAlphaMask(layer, mask)
		}
		draw.Draw(img, img.Bounds(), layer, image.Point{}, draw.Over)
	}
	stroke, err := roundedRectSVG(w, h, radius, "fill:none;stroke:"+hex(pcatGrey)+";stroke-width:1")
	if err == nil {
		draw.Draw(img, img.Bounds(), stroke, image.Point{}, draw.Over)
	}
	return img
}

func applyAlphaMask(dst, mask *image.RGBA) {
	if dst == nil || mask == nil {
		return
	}
	b := dst.Bounds().Intersect(mask.Bounds())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			di := dst.PixOffset(x, y)
			ma := uint32(mask.Pix[mask.PixOffset(x, y)+3])
			if ma == 0 {
				dst.Pix[di+0], dst.Pix[di+1], dst.Pix[di+2], dst.Pix[di+3] = 0, 0, 0, 0
				continue
			}
			if ma == 255 {
				continue
			}
			dst.Pix[di+0] = uint8(uint32(dst.Pix[di+0]) * ma / 255)
			dst.Pix[di+1] = uint8(uint32(dst.Pix[di+1]) * ma / 255)
			dst.Pix[di+2] = uint8(uint32(dst.Pix[di+2]) * ma / 255)
			dst.Pix[di+3] = uint8(uint32(dst.Pix[di+3]) * ma / 255)
		}
	}
}

func fillRect(dst *image.RGBA, x, y, w, h int, c color.RGBA) {
	if w <= 0 || h <= 0 || dst == nil {
		return
	}
	r := image.Rect(x, y, x+w, y+h).Intersect(dst.Bounds())
	if r.Empty() {
		return
	}
	draw.Draw(dst, r, image.NewUniform(c), image.Point{}, draw.Src)
}

func drawCpuBars(frame *image.RGBA, x0, y0, w, h int, usages []float64, fill, bg color.RGBA) {
	n := len(usages)
	if n == 0 || w <= 0 || h <= 0 {
		return
	}
	img := composeBarChart(w, h, hbarRadius, bg, func(layer *image.RGBA, inset, innerW, innerH, innerR int) {
		const gap = 1
		avail := innerW - gap*(n-1)
		if avail < n {
			avail = innerW
		}
		for i := 0; i < n; i++ {
			barStart := i * avail / n
			barEnd := (i + 1) * avail / n
			barW := barEnd - barStart
			if barW < 1 {
				continue
			}
			bx := inset + barStart + i*gap
			u := usages[i]
			if u < 0 {
				u = 0
			} else if u > 100 {
				u = 100
			}
			fillH := 0
			if u > 0 {
				fillH = int(math.Round(float64(innerH) * u / 100.0))
				if fillH < 1 {
					fillH = 1
				}
				if fillH > innerH {
					fillH = innerH
				}
			}
			if fillH > 0 {
				fillRect(layer, bx, inset+(innerH-fillH), barW, fillH, fill)
			}
		}
	})
	_ = blit(frame, img, x0, y0)
}

// hbarFillSVG is the hbar's fill: all corners rounded when full, otherwise
// rounded on the left only so the right end of a part fill stays sharp.
func hbarFillSVG(canvasW, canvasH, x, y, fillW, fillH, fr int, full bool, fillHex string) ([]byte, error) {
	var buf bytes.Buffer
	c := svg.New(&buf)
	c.Start(canvasW, canvasH)
	switch {
	case fillW <= 0 || fillH <= 0:
	case full || fr <= 0:
		c.Roundrect(x, y, fillW, fillH, fr, fr, "fill:"+fillHex)
	default:
		x0, y0 := x, y
		x1, y1 := x+fillW, y+fillH
		d := fmt.Sprintf("M%d %d H%d V%d H%d A%d %d 0 0 1 %d %d V%d A%d %d 0 0 1 %d %d Z",
			x0+fr, y0, x1, y1, x0+fr, fr, fr, x0, y1-fr, y0+fr, fr, fr, x0+fr, y0)
		c.Path(d, "fill:"+fillHex)
	}
	c.End()
	return buf.Bytes(), nil
}

func drawHBar(frame *image.RGBA, x0, y0, w, h int, pct float64, label string, fill, bg color.RGBA) {
	if w <= 0 || h <= 0 {
		return
	}
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	img := composeBarChart(w, h, hbarRadius, bg, func(layer *image.RGBA, inset, innerW, innerH, innerR int) {
		fillW := 0
		if pct > 0 && innerW > 0 {
			fillW = int(math.Round(float64(innerW) * pct / 100.0))
			if fillW < 1 {
				fillW = 1
			}
			if fillW > innerW {
				fillW = innerW
			}
		}
		if fillW <= 0 || innerH <= 0 {
			return
		}
		full := fillW >= innerW
		fr := innerR
		if fr > fillW/2 {
			fr = fillW / 2
		}
		if fr > innerH/2 {
			fr = innerH / 2
		}
		data, _ := hbarFillSVG(w, h, inset, inset, fillW, innerH, fr, full, hex(fill))
		fillImg, err := renderSvgAA(data, barFrameAAScale)
		if err != nil {
			fillRect(layer, inset, inset, fillW, innerH, fill)
			return
		}
		draw.Draw(layer, layer.Bounds(), fillImg, image.Point{}, draw.Over)
	})
	_ = blit(frame, img, x0, y0)
	if label != "" {
		face, _, err := getFace("unit")
		if err != nil {
			face, _, err = getFace("tiny")
		}
		if err == nil {
			drawTextWithAura(frame, label, x0+w/2, y0+h/2, face, pcatWhite, pcatBlack)
		}
	}
}

func barPct(data map[string]any, key string) float64 {
	switch n := data[key].(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	return 0
}

func barPresent(data map[string]any, key string) bool {
	b, _ := data[key].(bool)
	return b
}

// diskBarLabelFaces are tried largest first; the first that fits every bar wins.
var diskBarLabelFaces = []string{"unit", "tiny", "micro"}

// drawDiskBars is drawDiskBars: eMMC plus NVMe and SD when they are present,
// side by side, each bar carrying its name in white with a black outline.
func drawDiskBars(frame *image.RGBA, x0, y0, w, h int, fill, bg color.RGBA, data map[string]any) {
	if w <= 0 || h <= 0 {
		return
	}
	type diskBar struct {
		label string
		pct   float64
	}
	bars := []diskBar{{"eMMC", barPct(data, "DiskUsagePercent")}}
	if barPresent(data, "DiskNvmePresent") {
		bars = append(bars, diskBar{"NVMe", barPct(data, "DiskNvmePercent")})
	}
	if barPresent(data, "DiskSDPresent") {
		bars = append(bars, diskBar{"SD", barPct(data, "DiskSDPercent")})
	}
	const gap = 4
	n := len(bars)
	avail := w - gap*(n-1)
	if avail < 2*n {
		bars, n, avail = bars[:1], 1, w
	}
	labels := make([]string, n)
	widths := make([]int, n)
	xs := make([]int, n)
	for i := range bars {
		start, end := i*avail/n, (i+1)*avail/n
		labels[i] = bars[i].label
		widths[i] = end - start
		xs[i] = x0 + start + i*gap
	}
	// pickBarLabelFace: the face must be no taller than the bar and must
	// leave 3px of clear track either side of every label.
	var face font.Face
	for _, name := range diskBarLabelFaces {
		f, fh, err := getFace(name)
		if err != nil {
			continue
		}
		face = f
		fits := fh <= h
		for i, l := range labels {
			if !fits {
				break
			}
			if measure(f, l)+6 > widths[i] {
				fits = false
			}
		}
		if fits {
			break
		}
	}
	for i := range bars {
		drawHBar(frame, xs[i], y0, widths[i], h, bars[i].pct, "", fill, bg)
		if face != nil {
			drawTextWithAura(frame, labels[i], xs[i]+widths[i]/2, y0+h/2, face, pcatWhite, pcatBlack)
		}
	}
}

// ---------------------------------------------------------------------------
// Firmware chrome: top bar and footer. Templates cannot change these, but a
// layout has to sit well with them.
// ---------------------------------------------------------------------------

func drawSignalStrength(frame *image.RGBA, x0, y0 int, strength float64) {
	strengthInt := int(math.Ceil(strength * 4))
	var buf bytes.Buffer
	c := svg.New(&buf)
	c.Start(5*4+1*3, 15+6)
	for i := 0; i < 4; i++ {
		style := "fill:" + hex(pcatGrey)
		if i < strengthInt {
			style = "fill:white"
		}
		c.Roundrect(i*5+i, 15/4*(4-i), 5, 15/4*i+6, 2, 2, style)
	}
	c.End()
	if img, err := renderSvgAA(buf.Bytes(), 1); err == nil {
		_ = blit(frame, img, x0, y0)
	}
}

// drawBattery is the top bar's battery: body, nub, grey remainder, and the
// percentage centred on the digits' ink box.
func drawBattery(w, h int, soc float64, isCharging bool) *image.RGBA {
	if soc < 0 {
		soc = 0
	} else if soc > 100 {
		soc = 100
	}
	socBucket := int(soc)
	terminalWidth, terminalH := 3, 6
	if terminalH > h {
		terminalH = h
	}
	bodyW := w - terminalWidth
	if bodyW < 1 {
		bodyW = w
		terminalWidth = 0
	}
	var colorMain color.RGBA
	switch {
	case soc < 20:
		colorMain = pcatRed
	case isCharging:
		colorMain = pcatGreen
	default:
		colorMain = pcatWhite
	}
	r := batteryRadius
	if r > h/2 {
		r = h / 2
	}
	bodyTop := 1
	if h < 3 {
		bodyTop = 0
	}
	bodyH := h - bodyTop

	var buf bytes.Buffer
	c := svg.New(&buf)
	c.Start(w, h)
	c.Roundrect(0, bodyTop, bodyW-1, bodyH, r, r, "fill:"+hex(colorMain))
	if terminalWidth > 0 {
		tr := 1
		if tr > terminalH/2 {
			tr = terminalH / 2
		}
		c.Roundrect(bodyW, bodyTop+(bodyH-terminalH)/2, terminalWidth-1, terminalH, tr, tr, "fill:"+hex(colorMain))
	}
	c.End()
	img, err := renderSvgAA(buf.Bytes(), barFrameAAScale)
	if err != nil {
		img = image.NewRGBA(image.Rect(0, 0, w, h))
		fillRect(img, 0, 0, bodyW, h, colorMain)
	}
	// Recolour the empty part of the body grey, keeping the soft edges.
	startShadeX := int(math.Round(soc / 100.0 * float64(bodyW)))
	if startShadeX < 0 {
		startShadeX = 0
	}
	if startShadeX < w {
		for y := 0; y < h; y++ {
			for x := startShadeX; x < w; x++ {
				if px := img.RGBAAt(x, y); px.A != 0 {
					img.SetRGBA(x, y, color.RGBA{pcatGrey.R, pcatGrey.G, pcatGrey.B, px.A})
				}
			}
		}
	}
	face, _, err := getFace("clock")
	if err != nil {
		return img
	}
	textColor := pcatBlack
	if soc < 20 {
		textColor = pcatWhite
	}
	text := strconv.Itoa(socBucket)
	m := face.Metrics()
	ascent, descent := m.Ascent.Round(), m.Descent.Round()

	// Ink box of the whole string, relative to the pen origin and the baseline.
	inkTop, inkBot := 0, 0
	var inkLeft, inkRight fixed.Int26_6
	inkSet := false
	pen := fixed.Int26_6(0)
	for _, r := range text {
		b, adv, ok := face.GlyphBounds(r)
		if !ok {
			continue
		}
		top, bot := b.Min.Y.Ceil(), b.Max.Y.Ceil()
		left, right := pen+b.Min.X, pen+b.Max.X
		pen += adv
		if !inkSet {
			inkTop, inkBot, inkLeft, inkRight, inkSet = top, bot, left, right, true
			continue
		}
		if top < inkTop {
			inkTop = top
		}
		if bot > inkBot {
			inkBot = bot
		}
		if left < inkLeft {
			inkLeft = left
		}
		if right > inkRight {
			inkRight = right
		}
	}
	if !inkSet || inkBot <= inkTop {
		inkTop, inkBot = -ascent, descent
		inkLeft, inkRight = 0, fixed.I(measure(face, text))
	}
	drawnBodyW := bodyW - 1
	if drawnBodyW < 1 {
		drawnBodyW = bodyW
	}
	startX := ((fixed.I(drawnBodyW) - inkLeft - inkRight) / 2).Round()
	baseY := int(math.Round(float64(bodyTop) + float64(bodyH)/2 - float64(inkTop+inkBot)/2))
	if baseY+inkTop < bodyTop {
		baseY = bodyTop - inkTop
	}
	if baseY+inkBot > bodyTop+bodyH {
		baseY = bodyTop + bodyH - inkBot
	}
	drawTextAtBaseline(img, text, startX, baseY, face, textColor)
	return img
}

// ---------------------------------------------------------------------------
// Renderer
// ---------------------------------------------------------------------------

// Item is the report for one template element.
type Item struct {
	Idx   int
	Type  string
	Desc  string
	Rect  image.Rectangle // what was drawn, in template coordinates (0..172 x 266)
	Drawn bool
	// Frame: an empty bar chart, used as an outlined box around other content.
	// Disc: a dotSolid/dotCircle icon, used as a shape behind other content.
	Frame bool
	Disc  bool
	Notes []string
	Bads  []string
}

func (it *Item) note(format string, a ...any) { it.Notes = append(it.Notes, fmt.Sprintf(format, a...)) }
func (it *Item) bad(format string, a ...any)  { it.Bads = append(it.Bads, fmt.Sprintf(format, a...)) }

type Renderer struct {
	root  string // holds the firmware's assets/ folder
	cfg   Config
	data  map[string]any
	bg    color.RGBA
	clock string
	items []Item
}

func (r *Renderer) val(key string) (any, bool) {
	v, ok := r.data[key]
	return v, ok
}

// show is fmt.Sprintf("%v", v) for a stored value, "" when there is none.
func show(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func toInt(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int:
		return int64(n), true
	case int64:
		return n, true
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i, true
		}
	}
	return 0, false
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	}
	return 0, false
}

var errorSentinels = map[string]bool{"ERROR": true, "TIMEOUT": true, "PARSE_ERROR": true, "FILE_ERROR": true, "EXTRACT_ERROR": true}

// render draws one whole screen: top bar, this page's template, footer.
func (r *Renderer) render(page string, pages, current int) *image.RGBA {
	frame := image.NewRGBA(image.Rect(0, 0, LCDW, LCDH))
	draw.Draw(frame, frame.Bounds(), image.NewUniform(r.bg), image.Point{}, draw.Src)
	r.topBar(frame)
	middle := image.NewRGBA(image.Rect(0, 0, LCDW, MIDH))
	draw.Draw(middle, middle.Bounds(), image.NewUniform(r.bg), image.Point{}, draw.Src)
	r.items = nil
	for i, el := range r.cfg.DisplayTemplate.Elements[page] {
		r.items = append(r.items, r.element(middle, i, el))
	}
	r.findOverlaps()
	// The three regions go to the panel as they are: no compositing between
	// them. An alpha-blended copy would be wrong for the power graph, whose
	// pixels carry an alpha the panel ignores but a compositor would "fix"
	// into a different colour.
	draw.Draw(frame, image.Rect(0, TOPBARH, LCDW, TOPBARH+MIDH), middle, image.Point{}, draw.Src)
	r.footer(frame, pages, current)
	flattenLikePanel(frame)
	return frame
}

// flattenLikePanel drops the alpha channel, because that is what the display
// driver does: it reads each pixel's R, G and B bytes and never looks at A.
// Everything the template draws is composited opaque anyway, but the power
// graph writes semi-transparent pixels straight into the frame, and the panel
// shows their stored colour as is. Without this a PNG viewer would blend them
// again and show colours the device never will.
func flattenLikePanel(frame *image.RGBA) {
	for i := 3; i < len(frame.Pix); i += 4 {
		frame.Pix[i] = 255
	}
}

func (r *Renderer) topBar(frame *image.RGBA) {
	x0, y0 := LMARGIN, TMARGIN
	faceClock, _, _ := getFace("clock")
	faceTiny, _, _ := getFace("tiny")
	drawText(frame, r.clock, x0+2, y0-3, faceClock, pcatWhite, false)
	switch net := r.network(); {
	case net == "w":
		r.blit(frame, "assets/svg/eth.svg", x0+80, y0+2)
	case net == "i":
		r.blit(frame, "assets/svg/wifi.svg", x0+80, y0+2)
	case net == "5" || net == "4" || net == "3" || net == "c":
		if net == "c" {
			net = ""
		}
		drawSignalStrength(frame, x0+80, y0, r.signal())
		drawText(frame, net, x0+78, y0-6, faceTiny, pcatWhite, false)
	}
	soc, _ := toInt(r.data["BatterySoc"])
	charging, _ := r.data["BatteryCharging"].(bool)
	_ = blit(frame, drawBattery(49, 20, float64(soc), charging), x0+108, y0-1)
}

func (r *Renderer) blit(frame *image.RGBA, rel string, x, y int) {
	img, err := loadIcon(filepath.Join(r.root, filepath.FromSlash(rel)))
	if err != nil {
		fmt.Fprintln(os.Stderr, "p2render:", err)
		return
	}
	_ = blit(frame, img, x, y)
}

// network is renderTopBar's choice of uplink icon: "5"/"4"/"3" cellular,
// "c" cellular of unknown generation, "w" wired, "i" Wi-Fi-as-WAN, "" none.
func (r *Renderer) network() string {
	egress, gateway := show(r.data["ActiveEgress"]), show(r.data["GatewayDevice"])
	gen, _ := r.data["CellGeneration"].(string)
	switch {
	case egress == "wifi":
		return "i"
	case egress == "wan" || egress == "lan":
		return "w"
	case egress == "mobile" || gateway == "mobile":
		if gen == "" {
			return "c"
		}
		return gen
	case gateway == "wired":
		return "w"
	}
	return ""
}

func (r *Renderer) signal() float64 {
	if v, ok := toInt(r.data["ModemSignalStrength"]); ok {
		return float64(v) / 100.0
	}
	return 0.43
}

func (r *Renderer) footer(frame *image.RGBA, pages, current int) {
	cir, err1 := loadIcon(filepath.Join(r.root, "assets", "svg", "dotCircle.svg"))
	dot, err2 := loadIcon(filepath.Join(r.root, "assets", "svg", "dotSolid.svg"))
	if err1 != nil || err2 != nil {
		return
	}
	const whiteDotRadius, greyDotRadius = 8, 4
	xPart := 10 + whiteDotRadius*2
	x0 := (LCDW-(pages-1)*xPart)/2 - whiteDotRadius
	// The firmware draws the dots in their own 22px strip, 2px from its top,
	// and sends that strip as the bottom of the screen.
	const top = LCDH - FOOTERH + 2
	for i := 0; i < pages; i++ {
		if i == current {
			_ = blit(frame, cir, x0+i*xPart, top)
		} else {
			_ = blit(frame, dot, x0+i*xPart+greyDotRadius, top+greyDotRadius)
		}
	}
}

// ---- template elements ----

// inkRect is the box the glyphs of s actually cover. x is the pen's start and
// baseline its baseline, both in pixels.
func inkRect(face font.Face, s string, x, baseline int) image.Rectangle {
	if s == "" {
		return image.Rectangle{}
	}
	b, _ := font.BoundString(face, s)
	return image.Rect(x+b.Min.X.Floor(), baseline+b.Min.Y.Ceil(), x+b.Max.X.Ceil(), baseline+b.Max.Y.Ceil())
}

func missingGlyphs(face font.Face, s string) []string {
	var missing []string
	seen := map[rune]bool{}
	for _, c := range s {
		if c == plusMinus || seen[c] {
			continue
		}
		seen[c] = true
		if _, ok := face.GlyphAdvance(c); !ok {
			missing = append(missing, fmt.Sprintf("%q U+%04X", string(c), c))
		}
	}
	return missing
}

// pingLabel is pingSiteDisplay: "ping: host" for ICMP, the mode name otherwise.
func pingLabel(site, pingType string) string {
	site = strings.TrimPrefix(strings.TrimPrefix(site, "https://"), "http://")
	switch pingType {
	case "tcp":
		return "TCP " + site
	case "http":
		return "HTTP " + site
	case "https":
		return "HTTPS " + site
	default:
		return "ping: " + site
	}
}

// settle records where an element landed and checks it against the canvas.
func (r *Renderer) settle(it *Item, rect image.Rectangle) {
	if rect.Empty() {
		return
	}
	it.Drawn = true
	if !it.Disc && (rect.Min.X < 0 || rect.Min.Y < 0 || rect.Max.X > LCDW || rect.Max.Y > MIDH) {
		it.bad("CLIPPED %d,%d %dx%d runs past the 172x266 canvas", rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy())
	}
	if rect.Min.X < 5 || rect.Max.X > LCDW-5 {
		it.note("close to the screen edge (x %d..%d)", rect.Min.X, rect.Max.X)
	}
	it.Rect = rect.Intersect(image.Rect(0, 0, LCDW, MIDH))
}

func (r *Renderer) element(frame *image.RGBA, i int, el Element) Item {
	it := Item{Idx: i, Type: el.Type}
	if el.Enable == 0 {
		it.Desc = el.Label
		it.note("disabled")
		return it
	}
	switch el.Type {
	case "text":
		return r.textElement(frame, el, it)
	case "fixed_text":
		return r.fixedText(frame, el, it)
	case "vtext":
		return r.verticalText(frame, el, it)
	case "icon":
		return r.icon(frame, el, it)
	case "cpu_bars":
		return r.cpuBars(frame, el, it)
	case "hbar":
		return r.hbar(frame, el, it)
	case "disk_bars":
		it.Desc = "disk_bars"
		sz := el.box()
		if sz.Width <= 0 || sz.Height <= 0 {
			it.bad("NO SIZE: disk_bars needs size.width and size.height")
			return it
		}
		fill, _ := rgb(el.Color)
		drawDiskBars(frame, el.Position.X, el.Position.Y, sz.Width, sz.Height, fill, r.bg, r.data)
		r.settle(&it, image.Rect(el.Position.X, el.Position.Y, el.Position.X+sz.Width, el.Position.Y+sz.Height))
		return it
	case "graph":
		// The power graph is drawn here. The GPS compass draws inside its own
		// fixed box with only its colour configurable, so that one is reported
		// and not simulated.
		sz := el.box()
		if sz.Width <= 0 || sz.Height <= 0 {
			sz = Size{60, 25} // firmware default
		}
		it.Rect = image.Rect(el.Position.X, el.Position.Y, el.Position.X+sz.Width, el.Position.Y+sz.Height)
		it.Drawn = true
		if el.GraphConfig == nil {
			it.bad("graph without graph_config")
			return it
		}
		it.Desc = "graph " + el.GraphConfig.GraphType
		if el.GraphConfig.GraphType != "power" {
			it.note("not simulated; occupies its box")
			r.settle(&it, it.Rect)
			return it
		}
		if el.GraphConfig.TimeFrameMins > 0 {
			it.note("%d min window", el.GraphConfig.TimeFrameMins)
		} else {
			it.note("15 min window (firmware default)")
		}
		drawPowerGraph(frame, el.Position.X, el.Position.Y, sz.Width, sz.Height, r.powerSamples())
		r.settle(&it, it.Rect)
		return it
	default:
		it.bad("UNKNOWN type %q", el.Type)
		return it
	}
}

func (r *Renderer) textElement(frame *image.RGBA, el Element, it Item) Item {
	it.Desc = el.DataKey
	text := ""
	pingTimeout := false
	if v, ok := r.val(el.DataKey); ok && v != nil {
		if el.DataKey == "Ping0" || el.DataKey == "Ping1" {
			if n, isNum := toInt(v); isNum {
				if n < 0 {
					text, pingTimeout = "X", true
				} else {
					text = strconv.FormatInt(n, 10)
				}
			}
		} else {
			text = show(v)
			if errorSentinels[strings.TrimSpace(text)] {
				text = ""
			}
		}
	} else {
		it.note("no sample value")
	}
	text = strings.TrimSpace(text)
	if text == "" || text == "-" {
		it.note("hidden: nothing to show")
		return it
	}
	face, _, err := faceForText(el.Font, text)
	if err != nil {
		it.bad("NOFONT %v", err)
		return it
	}
	unitFace, _, err := getFace(el.UnitsFont)
	if err != nil {
		it.bad("NOFONT units_font %v: the whole element is skipped", err)
		return it
	}
	if m := missingGlyphs(face, text); len(m) > 0 {
		it.bad("NOGLYPH not in %s: %s", el.Font, strings.Join(m, " "))
	}
	clr, _ := rgb(el.Color)
	if pingTimeout {
		clr = pcatRed
		it.note("timeout: drawn as a red X")
	}
	centered := el.Align == "center"
	baseline := el.Position.Y + face.Metrics().Ascent.Round()
	mainW := measure(face, text)

	// Room before the right margin, unless "size".width pins the slot.
	avail := LCDW - el.Position.X - RMARGIN
	if centered {
		avail = LCDW - LMARGIN - RMARGIN
	}
	if w := el.box().Width; w > 0 {
		avail = w
	}
	if !pingTimeout && mainW > avail {
		x := el.Position.X
		if centered {
			x -= avail / 2
		}
		rect := drawTicker(frame, text, x, el.Position.Y, avail, face, clr, mainW)
		it.bad("TICKER %dpx wide in %dpx: scrolls", mainW, avail)
		r.settle(&it, rect)
		return it
	}

	xEnd, _ := drawText(frame, text, el.Position.X, el.Position.Y, face, clr, centered)
	rect := inkRect(face, text, xEnd-mainW, baseline)

	// Units share the value's baseline 1px past it, unless a <key>_Unit value
	// overrides the text, or units_below stacks the unit on its own line.
	if !pingTimeout {
		unit := el.Units
		if uv, ok := r.val(el.DataKey + "_Unit"); ok {
			if us, isStr := uv.(string); isStr {
				unit = us
			} else {
				it.bad("UNIT %s_Unit is not a string", el.DataKey)
			}
		}
		unitAscent := unitFace.Metrics().Ascent.Round()
		unitX, unitY := xEnd+1, baseline-unitAscent+el.UnitsDy
		if el.UnitsBelow > 0 {
			valueInk, _ := font.BoundString(face, text)
			unitInk, _ := font.BoundString(unitFace, unit)
			valueBottom := valueInk.Max.Y
			if valueBottom < 0 {
				valueBottom = 0
			}
			unitBaseline := (fixed.I(baseline) + valueBottom + fixed.I(el.UnitsBelow) - unitInk.Min.Y).Round()
			unitX, unitY = el.Position.X, unitBaseline-unitAscent+el.UnitsDy
		}
		if unit != "" {
			unitW := measure(unitFace, unit)
			// drawText skips text that lies wholly outside the canvas. That is
			// also how a layout can park a unit it does not want shown
			// (units_dy far below the page), so only count it when it lands.
			unitX0 := unitX
			if centered && el.UnitsBelow > 0 {
				unitX0 -= unitW / 2
			}
			unitBase := unitY + unitAscent
			unitDescent := unitFace.Metrics().Descent.Round()
			offCanvas := unitX0+unitW < 0 || unitX0 > LCDW || unitBase < -unitDescent || unitBase-unitAscent > MIDH
			uEnd, _ := drawText(frame, unit, unitX, unitY, unitFace, clr, centered && el.UnitsBelow > 0)
			if offCanvas {
				it.note("unit %q parked off-canvas", unit)
			} else {
				rect = rect.Union(inkRect(unitFace, unit, uEnd-unitW, unitBase))
				if m := missingGlyphs(unitFace, unit); len(m) > 0 {
					it.bad("NOGLYPH not in %s: %s", el.UnitsFont, strings.Join(m, " "))
				}
			}
		}
	}
	r.settle(&it, rect)
	return it
}

// isBlockFill reports whether every rune is a block element, i.e. the text
// is being used as paint rather than as something to read.
func isBlockFill(s string) bool {
	return s != "" && strings.TrimFunc(s, func(r rune) bool { return r >= 0x2580 && r <= 0x259F }) == ""
}

func (r *Renderer) fixedText(frame *image.RGBA, el Element, it Item) Item {
	// fixed_text uses the named font as is — there is no CJK fallback here,
	// so a Chinese label needs font "unit_cjk" spelled out.
	face, _, err := getFace(el.Font)
	if err != nil {
		it.bad("NOFONT %v", err)
		return it
	}
	clr, _ := rgb(el.Color)
	site0, site1 := r.cfg.PingSite0, r.cfg.PingSite1
	type0, type1 := r.cfg.PingType0, r.cfg.PingType1
	if v := show(r.data["__ping_site0"]); v != "" {
		site0 = v
	}
	if v := show(r.data["__ping_type0"]); v != "" {
		type0 = v
	}
	if v := show(r.data["__ping_site1"]); v != "" {
		site1 = v
	}
	if v := show(r.data["__ping_type1"]); v != "" {
		type1 = v
	}
	label := el.Label
	label = strings.ReplaceAll(label, "[ping_site0]", pingLabel(site0, type0))
	label = strings.ReplaceAll(label, "[ping_site1]", pingLabel(site1, type1))
	label = strings.ReplaceAll(label, "[ping_type0]", type0)
	label = strings.ReplaceAll(label, "[ping_type1]", type1)
	it.Desc = strconv.Quote(label)
	if isBlockFill(label) {
		// Solid blocks painted as text: a backdrop for whatever follows.
		it.Disc = true
	}
	if m := missingGlyphs(face, label); len(m) > 0 {
		it.bad("NOGLYPH not in %s: %s", el.Font, strings.Join(m, " "))
	}
	w := measure(face, label)
	xEnd, _ := drawText(frame, label, el.Position.X, el.Position.Y, face, clr, el.Align == "center")
	r.settle(&it, inkRect(face, label, xEnd-w, el.Position.Y+face.Metrics().Ascent.Round()))
	return it
}

func (r *Renderer) verticalText(frame *image.RGBA, el Element, it Item) Item {
	it.Desc = strconv.Quote(el.Label)
	face, fh, err := getFace(el.Font)
	if err != nil {
		it.bad("NOFONT %v", err)
		return it
	}
	clr, _ := rgb(el.Color)
	charW, lineH := 10, fh
	if s := el.box(); s.Width > 0 || s.Height > 0 {
		if s.Width > 0 {
			charW = s.Width
		}
		if s.Height > 0 {
			lineH = s.Height
		}
	}
	drawVerticalText(frame, el.Label, el.Position.X, el.Position.Y, charW, lineH, face, clr)
	// Report the glyphs' actual ink, cell by cell: the line box of the last
	// glyph runs past its ink and would overlap whatever sits right under it.
	faceAscent := face.Metrics().Ascent.Round()
	var rect image.Rectangle
	cy := el.Position.Y
	for _, c := range el.Label {
		s := string(c)
		rect = rect.Union(inkRect(face, s, el.Position.X+(charW-measure(face, s))/2, cy+faceAscent))
		cy += lineH
	}
	r.settle(&it, rect)
	return it
}

func (r *Renderer) icon(frame *image.RGBA, el Element, it Item) Item {
	it.Desc = el.IconPath
	if !strings.HasSuffix(strings.ToLower(el.IconPath), ".svg") {
		it.bad("UNSUPPORTED only .svg icons are rendered")
		return it
	}
	// The two dot assets are plain shapes; scaled up they serve as backdrops.
	// So does anything painted in the screen's own colour: it is a cut-out
	// that hollows a shape drawn before it (the slits across a sun disc).
	it.Disc = strings.Contains(el.IconPath, "dotSolid.svg") || strings.Contains(el.IconPath, "dotCircle.svg")
	path := filepath.Join(r.root, filepath.FromSlash(el.IconPath))
	x := el.Position.X
	if el.AnchorAfterDataKey != "" {
		// Anchored icon: it follows the rendered width of a value that varies.
		v, _ := r.val(el.AnchorAfterDataKey)
		if t := show(v); t == "" || t == "-" {
			it.note("hidden: anchor %s has no value", el.AnchorAfterDataKey)
			return it
		}
		name := el.AnchorFont
		if name == "" {
			name = "reg"
		}
		af, _, err := faceForText(name, show(v))
		if err != nil {
			it.bad("NOFONT anchor_font %v", err)
			return it
		}
		x = el.Position.X + measure(af, show(v)) + el.AnchorGap
	}
	if x < 0 || el.Position.Y < 0 {
		it.bad("BADPOS %d,%d: a negative coordinate draws nothing", x, el.Position.Y)
		return it
	}
	sz := el.box()
	if sz.Width < 0 || sz.Height < 0 {
		it.bad("BADSIZE %dx%d", sz.Width, sz.Height)
		return it
	}
	// A dimension left at 0 takes the viewBox's own size.
	icon, err := readSVG(path)
	if err != nil {
		it.bad("ICON %v", err)
		return it
	}
	if sz.Width == 0 {
		sz.Width = int(icon.ViewBox.W)
	}
	if sz.Height == 0 {
		sz.Height = int(icon.ViewBox.H)
	}
	var tint *color.RGBA
	if c, ok := rgb(el.Color); ok {
		tint = &c
		it.Disc = it.Disc || c == r.bg
	}
	if err := drawSVGTinted(frame, path, x, el.Position.Y, sz.Width, sz.Height, tint); err != nil {
		it.bad("ICON %v", err)
		return it
	}
	r.settle(&it, image.Rect(x, el.Position.Y, x+sz.Width, el.Position.Y+sz.Height))
	return it
}

func (r *Renderer) cpuBars(frame *image.RGBA, el Element, it Item) Item {
	it.Desc = "cpu_bars " + el.DataKey
	sz := el.box()
	if sz.Width <= 0 || sz.Height <= 0 {
		it.bad("NO SIZE: cpu_bars needs size.width and size.height")
		return it
	}
	var usages []float64
	_, hasData := r.val(el.DataKey)
	if v := r.data[el.DataKey]; hasData && v != nil {
		if arr, isArr := v.([]any); isArr {
			for _, u := range arr {
				if f, isNum := toFloat(u); isNum {
					usages = append(usages, f)
				}
			}
		} else {
			it.bad("BAD DATA %s should be a list of per-core percentages", el.DataKey)
		}
	}
	if len(usages) == 0 {
		usages = make([]float64, 8) // nothing sampled yet: an empty 8-core frame
		if !hasData {
			// No such key: the chart is only an outlined box, used as a frame.
			it.Frame = true
			it.note("outlined frame")
		}
	}
	fill, has := rgb(el.Color)
	if !has {
		fill = pcatYellow
	}
	drawCpuBars(frame, el.Position.X, el.Position.Y, sz.Width, sz.Height, usages, fill, r.bg)
	r.settle(&it, image.Rect(el.Position.X, el.Position.Y, el.Position.X+sz.Width, el.Position.Y+sz.Height))
	return it
}

func (r *Renderer) hbar(frame *image.RGBA, el Element, it Item) Item {
	it.Desc = "hbar " + el.DataKey
	sz := el.box()
	if sz.Width <= 0 || sz.Height <= 0 {
		sz = Size{100, 12}
		it.note("no size: firmware default 100x12")
	}
	pct, _ := toFloat(r.data[el.DataKey])
	label := ""
	if el.LabelDataKey != "" {
		label = show(r.data[el.LabelDataKey])
		if label != "" && el.Units != "" {
			label += el.Units
		}
	}
	it.Desc += " \"" + label + "\""
	if _, ok := r.val(el.DataKey); !ok {
		// No such key: an outlined box, used as a frame around other content.
		it.Frame = true
		it.note("outlined frame")
	}
	fill, has := rgb(el.Color)
	if !has {
		fill = pcatYellow
	}
	drawHBar(frame, el.Position.X, el.Position.Y, sz.Width, sz.Height, pct, label, fill, r.bg)
	r.settle(&it, image.Rect(el.Position.X, el.Position.Y, el.Position.X+sz.Width, el.Position.Y+sz.Height))
	return it
}

// findOverlaps reports content that collides. Decoration that is meant to sit
// behind later elements is judged by what it would spoil: a disc may lie under
// anything drawn after it, and an empty frame may surround it, but neither may
// cover what was drawn before, and nothing may cross a frame's border.
func (r *Renderer) findOverlaps() {
	for a := 0; a < len(r.items); a++ {
		for b := a + 1; b < len(r.items); b++ {
			A, B := &r.items[a], &r.items[b]
			if !A.Drawn || !B.Drawn || !A.Rect.Overlaps(B.Rect) {
				continue
			}
			if A.Disc {
				continue
			}
			if A.Frame && B.Rect.In(A.Rect.Inset(2)) {
				continue
			}
			A.bad("OVERLAP with #%d", B.Idx)
			B.bad("OVERLAP with #%d", A.Idx)
		}
	}
}

// ---- power graph (powerGraph.go) ----

type powerSample struct {
	seconds, watt float64
}

// powerSamples reads the sample data's "__power_samples": [[seconds since
// the first sample, watts], ...], oldest first, as the firmware records them.
func (r *Renderer) powerSamples() []powerSample {
	var out []powerSample
	if list, ok := r.data["__power_samples"].([]any); ok {
		for _, p := range list {
			if pair, ok := p.([]any); ok && len(pair) == 2 {
				if s, ok1 := toFloat(pair[0]); ok1 {
					if w, ok2 := toFloat(pair[1]); ok2 {
						out = append(out, powerSample{s, w})
					}
				}
			}
		}
	}
	return out
}

// drawPowerGraph is drawPowerGraph: a wattage curve over the window, on a
// darkened box with a zero axis. The colours are the firmware's, not the
// theme's — red above zero, green below, yellow near zero.
func drawPowerGraph(img *image.RGBA, x, y, width, height int, samples []powerSample) {
	if width <= 0 || height <= 0 {
		return
	}
	blend := func(bg, fg color.RGBA) color.RGBA {
		a := float64(fg.A) / 255.0
		return color.RGBA{
			R: uint8(float64(fg.R)*a + float64(bg.R)*(1-a)),
			G: uint8(float64(fg.G)*a + float64(bg.G)*(1-a)),
			B: uint8(float64(fg.B)*a + float64(bg.B)*(1-a)),
			A: uint8(math.Max(float64(bg.A), float64(fg.A))),
		}
	}
	if len(samples) < 2 {
		// Not enough data: a darkened box with a centred zero line.
		for dy := 0; dy < height; dy++ {
			for dx := 0; dx < width; dx++ {
				img.Set(x+dx, y+dy, blend(img.RGBAAt(x+dx, y+dy), color.RGBA{0, 0, 0, 60}))
			}
		}
		for dx := 0; dx < width; dx++ {
			img.Set(x+dx, y+height/2, color.RGBA{80, 80, 80, 120})
		}
		return
	}
	minPower, maxPower := samples[0].watt, samples[0].watt
	for _, s := range samples {
		minPower = math.Min(minPower, s.watt)
		maxPower = math.Max(maxPower, s.watt)
	}
	// Ensure a reasonable range that includes zero.
	if minPower > 0 {
		minPower = math.Min(minPower-0.5, -1.0)
	}
	if maxPower < 0 {
		maxPower = math.Max(maxPower+0.5, 1.0)
	}
	powerRange := maxPower - minPower
	if powerRange < 2.0 {
		center := (maxPower + minPower) / 2
		minPower, maxPower, powerRange = center-1.0, center+1.0, 2.0
	}
	for dy := 0; dy < height; dy++ {
		for dx := 0; dx < width; dx++ {
			img.Set(x+dx, y+dy, blend(img.RGBAAt(x+dx, y+dy), color.RGBA{0, 0, 0, 80}))
		}
	}
	if zeroY := y + int(float64(height)*(maxPower/powerRange)); zeroY >= y && zeroY < y+height {
		for dx := 0; dx < width; dx++ {
			img.Set(x+dx, zeroY, color.RGBA{128, 128, 128, 160})
		}
	}
	timeRange := samples[len(samples)-1].seconds - samples[0].seconds
	if timeRange == 0 {
		timeRange = 1
	}
	for i := 1; i < len(samples); i++ {
		t1 := samples[i-1].seconds - samples[0].seconds
		t2 := samples[i].seconds - samples[0].seconds
		x1 := x + int(float64(width)*t1/timeRange)
		x2 := x + int(float64(width)*t2/timeRange)
		y1 := y + int(float64(height)*(maxPower-samples[i-1].watt)/powerRange)
		y2 := y + int(float64(height)*(maxPower-samples[i].watt)/powerRange)
		avg := (samples[i-1].watt + samples[i].watt) / 2
		line := color.RGBA{255, 255, 100, 200}
		switch {
		case avg > 0.1:
			line = color.RGBA{255, 100, 100, 200}
		case avg < -0.1:
			line = color.RGBA{100, 255, 100, 200}
		}
		drawPixelLine(img, x1, y1, x2, y2, line)
	}
}

// drawPixelLine is drawLine: Bresenham, one set pixel per step, clipped by
// skipping points that fall outside the image.
func drawPixelLine(img *image.RGBA, x0, y0, x1, y1 int, clr color.RGBA) {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	dx, dy := abs(x1-x0), abs(y1-y0)
	sx, sy := -1, -1
	if x0 < x1 {
		sx = 1
	}
	if y0 < y1 {
		sy = 1
	}
	err := dx - dy
	for {
		if x0 >= 0 && y0 >= 0 && x0 < img.Bounds().Max.X && y0 < img.Bounds().Max.Y {
			img.Set(x0, y0, clr)
		}
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

// ---------------------------------------------------------------------------
// Config checking and reporting
// ---------------------------------------------------------------------------

// unknownFields lists template keys the firmware's structs do not have; such
// keys are dropped silently when the config is loaded.
func unknownFields(generic map[string]any) []string {
	allowed := map[string]bool{}
	t := reflect.TypeOf(Element{})
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("json")
		if j := strings.IndexByte(tag, ','); j >= 0 {
			tag = tag[:j]
		}
		allowed[tag] = true
	}
	var found []string
	tpl, _ := generic["display_template"].(map[string]any)
	for k := range tpl {
		if k != "elements" && k != "bg_color" {
			found = append(found, fmt.Sprintf("display_template.%q is not a field the firmware reads", k))
		}
	}
	elements, _ := tpl["elements"].(map[string]any)
	for page, pv := range elements {
		list, _ := pv.([]any)
		for i, ev := range list {
			em, _ := ev.(map[string]any)
			var bad []string
			for k := range em {
				if !allowed[k] {
					bad = append(bad, k)
				}
			}
			if len(bad) > 0 {
				sort.Strings(bad)
				found = append(found, fmt.Sprintf("%s[%d]: unknown field(s) %s — the firmware ignores them", page, i, strings.Join(bad, ", ")))
			}
		}
	}
	sort.Strings(found)
	return found
}

func pageNum(key string) (int, bool) {
	if !strings.HasPrefix(key, "page") {
		return 0, false
	}
	n, err := strconv.Atoi(key[4:])
	return n, err == nil
}

// gpsPage reports whether the last page is the GPS page: the firmware only
// recognises it there, and keeps it hidden until GPS is switched on.
func gpsPage(cfg *Config, pages []string) bool {
	if len(pages) == 0 {
		return false
	}
	for _, el := range cfg.DisplayTemplate.Elements[pages[len(pages)-1]] {
		if strings.HasPrefix(el.DataKey, "Gps") {
			return true
		}
	}
	return false
}

func pad(s string, n int) string {
	runes := []rune(s)
	if len(runes) > n {
		return string(runes[:n-1]) + "…"
	}
	return s + strings.Repeat(" ", n-len(runes))
}

// printThemePalette is wifiQrThemePalette: the SMS and Wi-Fi QR pages are not
// drawn from the template, so the firmware reads their three colours off the
// first element of each role it meets in page order — fixed_text is the label
// colour, bar charts and large fonts the value colour, any other text the
// info colour. A muted element early in the list quietly recolours those
// pages, so the choice is reported along with where it came from.
func printThemePalette(cfg *Config, pages []string) {
	bigFonts := map[string]bool{"huge": true, "gigantic": true, "big": true, "reg": true}
	pal := map[string]color.RGBA{"primary": pcatYellow, "accent": pcatYellow, "data": pcatWhite}
	from := map[string]string{}
roles:
	for pi, page := range pages {
		for i, el := range cfg.DisplayTemplate.Elements[page] {
			if len(from) == 3 {
				break roles
			}
			if len(el.Color) < 3 || el.Type == "icon" {
				continue
			}
			role := "data"
			switch {
			case el.Type == "fixed_text":
				role = "accent"
			case el.Type == "cpu_bars" || el.Type == "hbar" || el.Type == "disk_bars" || bigFonts[el.Font]:
				role = "primary"
			}
			if _, ok := from[role]; ok {
				continue
			}
			pal[role] = color.RGBA{uint8(el.Color[0]), uint8(el.Color[1]), uint8(el.Color[2]), 255}
			from[role] = fmt.Sprintf("page%d #%d (%s %s)", pi, i, el.Type, el.DataKey)
		}
	}
	fmt.Println("colours the SMS and Wi-Fi QR pages take from this template:")
	for _, role := range []string{"primary", "accent", "data"} {
		if s, ok := from[role]; ok {
			fmt.Printf("  %-7s %s  <- %s\n", role, hex(pal[role]), s)
		} else {
			fmt.Printf("  %-7s %s  <- no %s element, firmware default\n", role, hex(pal[role]), role)
		}
	}
	fmt.Println()
}

func (it *Item) problems() []string { return append(append([]string{}, it.Bads...), it.Notes...) }

// report prints one page and returns how many of its elements have errors.
func report(set, page string, items []Item) (errors int) {
	fmt.Printf("\n── %s · %s ──\n", set, page)
	fmt.Println("   #  type         what                           x    y    w    h  flags")
	for _, it := range items {
		line := fmt.Sprintf("  %2d  %s  %s", it.Idx, pad(it.Type, 11), pad(it.Desc, 29))
		if it.Drawn {
			line += fmt.Sprintf("%4d %4d %4d %4d", it.Rect.Min.X, it.Rect.Min.Y, it.Rect.Dx(), it.Rect.Dy())
		} else {
			line += "   -    -    -    -"
		}
		if p := it.problems(); len(p) > 0 {
			line += "  " + strings.Join(p, "; ")
		}
		fmt.Println(line)
		if len(it.Bads) > 0 {
			errors++
		}
	}
	return errors
}

// ---------------------------------------------------------------------------
// Output
// ---------------------------------------------------------------------------

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

// montage lays existing PNGs out on one sheet, cols per row.
func montage(outPath string, paths []string, cols int) error {
	var frames []*image.RGBA
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		rgba, ok := img.(*image.RGBA)
		if !ok {
			rgba = image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
			draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
		}
		frames = append(frames, rgba)
	}
	return writePNG(outPath, sheet(frames, 1, cols))
}

// scaleUp enlarges by whole-pixel repetition, so every device pixel stays
// visible as a crisp block.
func scaleUp(src *image.RGBA, k int) *image.RGBA {
	if k <= 1 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w*k, h*k))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := src.RGBAAt(x, y)
			for dy := 0; dy < k; dy++ {
				row := dst.Pix[(y*k+dy)*dst.Stride+x*4*k : (y*k+dy)*dst.Stride+(x+1)*4*k]
				for dx := 0; dx < k; dx++ {
					row[dx*4], row[dx*4+1], row[dx*4+2], row[dx*4+3] = c.R, c.G, c.B, c.A
				}
			}
		}
	}
	return dst
}

// sheet lays pages out side by side, wrapping after cols pages (0 = one row).
func sheet(frames []*image.RGBA, k, cols int) *image.RGBA {
	const gap, pad = 22, 22
	if len(frames) == 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	if cols <= 0 {
		cols = len(frames)
	}
	w, h := frames[0].Bounds().Dx()*k, frames[0].Bounds().Dy()*k
	rows := (len(frames) + cols - 1) / cols
	out := image.NewRGBA(image.Rect(0, 0, pad*2+cols*w+(cols-1)*gap, pad*2+rows*h+(rows-1)*gap))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.RGBA{0x1a, 0x1d, 0x21, 255}), image.Point{}, draw.Src)
	for i, f := range frames {
		x := pad + (i%cols)*(w+gap)
		y := pad + (i/cols)*(h+gap)
		// A frame is opaque, so a plain copy is the same as compositing it.
		draw.Draw(out, image.Rect(x, y, x+w, y+h), scaleUp(f, k), image.Point{}, draw.Src)
	}
	return out
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------

func main() {
	root := flag.String("root", "", "folder that holds the firmware's assets directory (fonts/ and svg/)")
	cfgPath := flag.String("config", "", "display config JSON: a full config or a user_config")
	dataFlag := flag.String("data", "", "comma-separated sample-data JSON files, one rendering each")
	outDir := flag.String("out", "preview", "output directory")
	scale := flag.Int("scale", 3, "integer upscale factor for the PNGs")
	clock := flag.String("time", "20:28", "clock shown in the top bar")
	forceBlack := flag.Bool("black", false, "ignore bg_color and render on pure black")
	strict := flag.Bool("strict", false, "exit with status 1 when any error is reported")
	columns := flag.Int("columns", 0, "pages per row in all.png (0 = a single row)")
	showGps := flag.Bool("gps", false, "include the GPS page in all.png (it is hidden on the device until GPS is switched on)")
	// -metrics only prints the glyph geometry of every font: where the ink of
	// digits, capitals and lowercase sits in the line box, and how wide they are.
	metrics := flag.Bool("metrics", false, "print glyph geometry for every font and exit")
	// -widths measures strings: comma-separated font=text items.
	widths := flag.String("widths", "", "measure text widths and exit, e.g. huge=0.00,unit=Mbps")
	// -montage joins PNGs that already exist (e.g. one page from several
	// styles) into a single image, -columns per row, and exits.
	montageOut := flag.String("montage", "", "join existing PNGs into this file and exit")
	montageIn := flag.String("inputs", "", "comma-separated PNGs for -montage")
	flag.Parse()
	if *montageOut != "" {
		if *montageIn == "" {
			flag.Usage()
			os.Exit(2)
		}
		if err := montage(*montageOut, strings.Split(*montageIn, ","), *columns); err != nil {
			fmt.Fprintln(os.Stderr, "p2render:", err)
			os.Exit(1)
		}
		return
	}
	if *root == "" {
		flag.Usage()
		os.Exit(2)
	}
	fonts = buildFontTable(*root)
	if *metrics {
		printGlyphGeometry()
		return
	}
	if *widths != "" {
		for _, item := range strings.Split(*widths, ",") {
			name, text, _ := strings.Cut(item, "=")
			face, _, err := getFace(name)
			if err != nil {
				fmt.Println(item, "ERROR", err)
				continue
			}
			m := face.Metrics()
			r := inkRect(face, text, 0, m.Ascent.Round())
			note := ""
			if missing := missingGlyphs(face, text); len(missing) > 0 {
				note = "   MISSING GLYPH (drawn as a box): " + strings.Join(missing, " ")
			}
			fmt.Printf("%-9s %-34q width %3d   ink y %3d..%3d (x %d..%d)%s\n", name, text, measure(face, text), r.Min.Y, r.Max.Y, r.Min.X, r.Max.X, note)
		}
		return
	}
	if *cfgPath == "" || *dataFlag == "" {
		flag.Usage()
		os.Exit(2)
	}
	err := run(*root, *cfgPath, strings.Split(*dataFlag, ","), *outDir, *scale, *clock, *forceBlack, *columns, *showGps)
	if err != nil {
		fmt.Fprintln(os.Stderr, "p2render:", err)
		os.Exit(1)
	}
	if *strict && totalErrors > 0 {
		os.Exit(1)
	}
}

// printGlyphGeometry shows, per font, where the ink of a digit, a capital and
// a lowercase letter falls inside the line box (0 is the line's top edge), and
// the advance of each — the grid a layout is built on.
func printGlyphGeometry() {
	names := make([]string, 0, len(fonts))
	for name := range fonts {
		names = append(names, name)
	}
	sort.Strings(names)
	fmt.Println("font      size  line   digit top..bot  adv   cap top..bot  adv   lower top..bot  adv")
	for _, name := range names {
		face, h, err := getFace(name)
		if err != nil {
			fmt.Printf("%-9s  %5.0f  ERROR %v\n", name, fonts[name].size, err)
			continue
		}
		base := face.Metrics().Ascent.Round()
		line := fmt.Sprintf("%-9s  %5.0f  %4d", name, fonts[name].size, h)
		for _, s := range []string{"0", "A", "a"} {
			r := inkRect(face, s, 0, base)
			if s == "a" && name != "unit_cjk" {
				if _, ok := face.GlyphAdvance('a'); !ok {
					line += "   (no lowercase)"
					break
				}
			}
			line += fmt.Sprintf("   %3d..%-3d %4d", r.Min.Y, r.Max.Y, measure(face, s))
		}
		fmt.Println(line)
	}
}

var totalErrors int

func run(root, cfgPath string, dataPaths []string, outDir string, scale int, clock string, forceBlack bool, columns int, showGps bool) error {
	fonts = buildFontTable(root)
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	printFontTable()
	for _, u := range unknownFields(generic) {
		fmt.Println("config:", u)
	}

	var names []string
	for k := range cfg.DisplayTemplate.Elements {
		if _, ok := pageNum(k); !ok {
			fmt.Printf("config: page %q is not \"pageN\" and is never shown\n", k)
			continue
		}
		names = append(names, k)
	}
	sort.Slice(names, func(a, b int) bool {
		na, _ := pageNum(names[a])
		nb, _ := pageNum(names[b])
		return na < nb
	})
	if len(names) == 0 {
		return fmt.Errorf("config has no pages")
	}
	isGps := gpsPage(&cfg, names)
	dots := len(names)
	if isGps {
		dots--
		fmt.Printf("pages: %d (the last one is the GPS page: hidden until GPS is switched on)\n\n", len(names))
	} else {
		fmt.Printf("pages: %d\n\n", len(names))
	}
	scanned := names
	if isGps {
		scanned = names[:len(names)-1]
	}
	printThemePalette(&cfg, scanned)

	for _, path := range dataPaths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var data map[string]any
		if err := json.Unmarshal(raw, &data); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		set := show(data["__name"])
		if set == "" {
			set = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		}
		bg := pcatBlack
		if !forceBlack && len(cfg.DisplayTemplate.BgColor) >= 3 {
			bg = color.RGBA{uint8(cfg.DisplayTemplate.BgColor[0]), uint8(cfg.DisplayTemplate.BgColor[1]), uint8(cfg.DisplayTemplate.BgColor[2]), 255}
		}
		r := &Renderer{root: root, cfg: cfg, data: data, bg: bg, clock: clock}
		dir := filepath.Join(outDir, set)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		fmt.Printf("\n══ sample data \"%s\" (background %s) ══", set, hex(bg))
		var frames []*image.RGBA
		setErrors := 0
		for i, page := range names {
			frame := r.render(page, dots, i)
			if !(isGps && i == len(names)-1) || showGps {
				frames = append(frames, frame)
			}
			setErrors += report(set, page, r.items)
			if err := writePNG(filepath.Join(dir, page+".png"), scaleUp(frame, scale)); err != nil {
				return err
			}
		}
		if err := writePNG(filepath.Join(dir, "all.png"), sheet(frames, scale, columns)); err != nil {
			return err
		}
		fmt.Printf("\n→ %s: %d element(s) with errors; images in %s\n", set, setErrors, dir)
		totalErrors += setErrors
	}
	return nil
}
