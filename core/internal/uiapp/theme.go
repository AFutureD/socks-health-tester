package uiapp

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/proxypulse/healthcore/internal/score"
	"github.com/proxypulse/healthcore/internal/types"
)

// Semantic fluid palette calibrated for airy macOS light & deep obsidian dark surfaces.
type palette struct {
	dark       bool
	bg         ui.Color
	surface    ui.Color
	surfaceAlt ui.Color
	hoverBg    ui.Color
	hairline   ui.Color
	shadow     ui.Color
	text       ui.Color
	secondary  ui.Color
	muted      ui.Color
	accent     ui.Color
	accentSoft ui.Color
	green      ui.Color
	greenSoft  ui.Color
	amber      ui.Color
	amberSoft  ui.Color
	red        ui.Color
	redSoft    ui.Color
	sky        ui.Color
	skySoft    ui.Color
	violet     ui.Color
	violetSoft ui.Color
}

func makePalette(t *ui.Theme) palette {
	if t.Dark {
		return palette{
			dark:       true,
			bg:         ui.RGB(13, 17, 23),
			surface:    ui.RGB(20, 26, 35),
			surfaceAlt: ui.RGB(26, 33, 44),
			hoverBg:    ui.RGBA(255, 255, 255, 0.045),
			hairline:   ui.RGBA(226, 232, 240, 0.09),
			shadow:     ui.RGBA(0, 0, 0, 0.45),
			text:       ui.RGB(238, 243, 248),
			secondary:  ui.RGB(186, 198, 214),
			muted:      ui.RGB(132, 146, 166),
			accent:     ui.RGB(45, 212, 191),
			accentSoft: ui.RGBA(45, 212, 191, 0.14),
			green:      ui.RGB(52, 211, 153),
			greenSoft:  ui.RGBA(16, 185, 129, 0.14),
			amber:      ui.RGB(251, 191, 36),
			amberSoft:  ui.RGBA(245, 158, 11, 0.15),
			red:        ui.RGB(248, 113, 113),
			redSoft:    ui.RGBA(239, 68, 68, 0.15),
			sky:        ui.RGB(56, 189, 248),
			skySoft:    ui.RGBA(14, 165, 233, 0.14),
			violet:     ui.RGB(167, 139, 250),
			violetSoft: ui.RGBA(139, 92, 246, 0.15),
		}
	}
	return palette{
		dark:       false,
		bg:         ui.RGB(246, 247, 249),
		surface:    ui.RGB(255, 255, 255),
		surfaceAlt: ui.RGB(241, 244, 248),
		hoverBg:    ui.RGBA(15, 23, 42, 0.035),
		hairline:   ui.RGBA(15, 23, 42, 0.075),
		shadow:     ui.RGBA(15, 23, 42, 0.09),
		text:       ui.RGB(17, 24, 34),
		secondary:  ui.RGB(62, 74, 92),
		muted:      ui.RGB(110, 122, 140),
		accent:     ui.RGB(13, 148, 136),
		accentSoft: ui.RGBA(13, 148, 136, 0.11),
		green:      ui.RGB(5, 150, 105),
		greenSoft:  ui.RGBA(16, 185, 129, 0.11),
		amber:      ui.RGB(217, 119, 6),
		amberSoft:  ui.RGBA(245, 158, 11, 0.12),
		red:        ui.RGB(220, 38, 38),
		redSoft:    ui.RGBA(239, 68, 68, 0.11),
		sky:        ui.RGB(2, 132, 199),
		skySoft:    ui.RGBA(14, 165, 233, 0.11),
		violet:     ui.RGB(124, 58, 237),
		violetSoft: ui.RGBA(124, 58, 237, 0.11),
	}
}

func withAlpha(c ui.Color, a uint8) ui.Color {
	return ui.Color{R: c.R, G: c.G, B: c.B, A: a}
}

func (p palette) scoreColor(sc int) ui.Color {
	switch {
	case sc >= 85:
		return p.green
	case sc >= 70:
		return p.sky
	case sc >= 55:
		return p.amber
	default:
		return p.red
	}
}

func (p palette) flowColor(f score.FlowKind) (fg, bg ui.Color) {
	switch f {
	case score.FlowSmooth:
		return p.green, p.greenSoft
	case score.FlowNarrow, score.FlowChoppy:
		return p.amber, p.amberSoft
	case score.FlowBroken, score.FlowDead:
		return p.red, p.redSoft
	default:
		return p.muted, p.surfaceAlt
	}
}

func (p palette) levelColors(level string) (fg, bg ui.Color) {
	switch level {
	case "good":
		return p.green, p.greenSoft
	case "warn":
		return p.amber, p.amberSoft
	case "bad":
		return p.red, p.redSoft
	default:
		return p.muted, p.surfaceAlt
	}
}

func (p palette) protocolColors(proto string) (fg, bg ui.Color) {
	switch strings.ToLower(proto) {
	case "anytls":
		return p.violet, p.violetSoft
	case "ss", "shadowsocks":
		return p.sky, p.skySoft
	case "socks5":
		return p.accent, p.accentSoft
	case "trojan", "vless", "vmess":
		return p.amber, p.amberSoft
	default:
		return p.muted, p.surfaceAlt
	}
}

func shortSourceName(name string) string {
	s := strings.TrimSpace(name)
	runes := []rune(s)
	if len(runes) > 10 {
		return string(runes[:9]) + "…"
	}
	return s
}

func pillBadge(c *ui.Context, label string, fg, bg ui.Color) {
	ui.Box(c).Background(bg).Radius(99).Padding(2.5, 8).Children(func() {
		ui.Text(c, label).FontSize(10.5).FontWeight(600).TextColor(fg)
	})
}

func pillBadgeWithIcon(c *ui.Context, icon *ui.SVG, label string, fg, bg ui.Color) {
	ui.Row(c).Background(bg).Radius(99).Padding(3, 8.5, 3, 7).AlignItems(ui.Center).Gap(4.5).Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Width(12).Height(12).TextColor(fg)
		}
		ui.Text(c, label).FontSize(10.5).FontWeight(600).TextColor(fg)
	})
}

func iconBadge(c *ui.Context, icon *ui.SVG, fg, bg ui.Color, tip string) {
	el := ui.Box(c).Background(bg).Radius(5.5).Padding(2.5, 4.5).Center()
	if tip != "" {
		el = el.Tooltip(tip)
	}
	el.Children(func() {
		ui.Icon(c, icon).Width(11).Height(11).TextColor(fg)
	})
}

func protocolBadge(c *ui.Context, pal palette, proto string) {
	fg, bg := pal.protocolColors(proto)
	pillBadge(c, strings.ToUpper(proto), fg, bg)
}

func iconBtn(c *ui.Context, pal palette, key string, svg *ui.SVG, tip string, active bool) bool {
	el := ui.Box(c.Key(key)).Width(32).Height(32).Radius(8).Center().Cursor(ui.CursorPointer).Tooltip(tip)
	hov := el.Hovered()
	bg := ui.Transparent
	fg := pal.muted
	if active {
		bg = pal.accentSoft
		fg = pal.accent
	} else if hov {
		bg = pal.hoverBg
		fg = pal.text
	}
	el.Background(bg).Children(func() {
		ui.Icon(c, svg).Width(16.5).Height(16.5).TextColor(fg)
	})
	return el.Clicked()
}

func outlinedIconBtn(c *ui.Context, pal palette, key string, svg *ui.SVG, tip string, active, dot bool) bool {
	el := ui.Row(c.Key(key)).Height(32).MinWidth(32).Radius(9).Padding(0, 8).AlignItems(ui.Center).Justify(ui.Center).Gap(4).Cursor(ui.CursorPointer).Tooltip(tip)
	hov := el.Hovered()
	bg := pal.surface
	bc := pal.hairline
	fg := pal.secondary
	if active {
		bg = pal.accentSoft
		bc = withAlpha(pal.accent, 90)
		fg = pal.accent
	} else if hov {
		bg = pal.surfaceAlt
		fg = pal.text
	}
	el.Background(bg).Border(1, bc).Children(func() {
		ui.Icon(c, svg).Width(15.5).Height(15.5).TextColor(fg)
		if dot {
			ui.Box(c).Width(5).Height(5).Radius(2.5).Background(pal.accent)
		}
	})
	return el.Clicked()
}

func tintedIconBtn(c *ui.Context, pal palette, key string, svg *ui.SVG, tip string, fg, bg ui.Color, size, iconSize float32) bool {
	rad := float32(8)
	if size >= 32 {
		rad = 9
	}
	el := ui.Box(c.Key(key)).Width(size).Height(size).Radius(rad).Center().Cursor(ui.CursorPointer).Tooltip(tip)
	drawBg := bg
	if el.Hovered() {
		if bg == ui.Transparent {
			drawBg = pal.surfaceAlt
		} else {
			drawBg = withAlpha(fg, 44)
		}
	}
	el.Background(drawBg).Children(func() {
		ui.Icon(c, svg).Width(iconSize).Height(iconSize).TextColor(fg)
	})
	return el.Clicked()
}

func ghostChip(c *ui.Context, pal palette, key, label string, active bool) bool {
	el := ui.Box(c.Key(key)).Height(28).Radius(7.5).Padding(0, 10).Center().Cursor(ui.CursorPointer)
	hov := el.Hovered()
	bg := ui.Transparent
	fg := pal.muted
	fw := 500
	if active {
		bg = pal.accentSoft
		fg = pal.accent
		fw = 600
	} else if hov {
		bg = pal.hoverBg
		fg = pal.text
	}
	el.Background(bg).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(fw).TextColor(fg)
	})
	return el.Clicked()
}

func ghostIconChip(c *ui.Context, pal palette, key string, icon *ui.SVG, iconCol ui.Color, label string, active bool) bool {
	el := ui.Row(c.Key(key)).Height(28).Radius(7.5).Padding(0, 10, 0, 8.5).AlignItems(ui.Center).Gap(5).Cursor(ui.CursorPointer)
	hov := el.Hovered()
	bg := ui.Transparent
	fg := pal.muted
	fw := 500
	if active {
		bg = pal.accentSoft
		fg = pal.accent
		fw = 600
	} else if hov {
		bg = pal.hoverBg
		fg = pal.text
	}
	icCol := fg
	if iconCol != (ui.Color{}) {
		icCol = iconCol
	}
	el.Background(bg).Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Width(13.5).Height(13.5).TextColor(icCol)
		}
		ui.Text(c, label).FontSize(12).FontWeight(fw).TextColor(fg)
	})
	return el.Clicked()
}

func softIconButton(c *ui.Context, pal palette, key string, icon *ui.SVG, label, tip string, disabled bool) bool {
	el := ui.Row(c.Key(key)).Height(32).Radius(9).Padding(0, 11).AlignItems(ui.Center).Gap(6)
	if !disabled {
		el = el.Cursor(ui.CursorPointer)
	}
	if tip != "" {
		el = el.Tooltip(tip)
	}
	bg := pal.surface
	fg := pal.secondary
	if disabled {
		fg = withAlpha(pal.muted, 130)
	} else if el.Hovered() {
		bg = pal.surfaceAlt
		fg = pal.text
	}
	el.Background(bg).Border(1, pal.hairline).Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Width(14.5).Height(14.5).TextColor(fg)
		}
		if label != "" {
			ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(fg)
		}
	})
	return !disabled && el.Clicked()
}

// flowBrandMark draws the signature Dual-Arc Flow geometric symbol ("双弧通流") directly on Metal GPU.
// When active is true (probing or watching), the fluid arcs shimmer with a live travelling highlight.
func flowBrandMark(c *ui.Context, pal palette, active bool) {
	ui.Box(c).Width(28).Height(28).Radius(8).Draw(func(p *ui.Painter, r ui.Rect) {
		// Soft tinted enclosure
		bg := pal.accentSoft
		if active {
			bg = withAlpha(pal.accent, 42)
		}
		p.Fill(r, bg, 8)
		p.Stroke(r, withAlpha(pal.accent, 55), 8, 1)

		var phase float64
		if active {
			p.AnimationFrame()
			phase = float64(p.Now().UnixMilli()%2400) / 2400.0 * 2 * math.Pi
		}

		// Draw 2 harmonic fluid curves crossing left -> right
		for layer := 0; layer < 2; layer++ {
			var path ui.Path
			path.Cap(ui.RoundCap)
			yBase := r.Y + r.H*0.42
			if layer == 1 {
				yBase = r.Y + r.H*0.64
			}
			x0 := r.X + 5
			x1 := r.X + r.W - 5
			steps := 18
			for i := 0; i <= steps; i++ {
				u := float64(i) / float64(steps)
				x := x0 + float32(u)*(x1-x0)
				amp := 3.1
				if layer == 1 {
					amp = 2.6
				}
				y := yBase - float32(math.Sin(u*math.Pi*1.5-phase+float64(layer)*0.8)*amp)
				if i == 0 {
					path.MoveTo(x, y)
				} else {
					path.LineTo(x, y)
				}
			}
			col := pal.accent
			w := float32(2.0)
			if layer == 1 {
				col = withAlpha(pal.accent, 130)
				w = 1.6
			}
			p.StrokePath(&path, w, col)
		}

		// Travelling droplet cue when active, resting end-point when calm
		dotU := 0.92
		if active {
			dotU = float64(p.Now().UnixMilli()%1800) / 1800.0
		}
		dx := r.X + 5 + float32(dotU)*(r.W-10)
		dy := r.Y + r.H*0.42 - float32(math.Sin(dotU*math.Pi*1.5-phase)*3.1)
		p.Fill(ui.Rect{X: dx - 1.9, Y: dy - 1.9, W: 3.8, H: 3.8}, pal.accent, 2)
	})
}

// flowSignatureCanvas draws the wide, unmistakable living Flow Signature ("流态纹") on Metal GPU.
// Used both at ~148x28 inside the Panoramic Flow Stream and at full-bleed ~420x88 in the Deep-Dive Drawer.
func flowSignatureCanvas(c *ui.Context, pal palette, flow score.FlowKind, probing bool, width, height float32, animate bool) {
	box := ui.Box(c).Height(height)
	if width > 0 {
		box = box.Width(width)
	}
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W < 12 || r.H < 8 {
			return
		}
		var phase float64
		if animate || probing {
			p.AnimationFrame()
			phase = float64(p.Now().UnixMilli()%3200) / 3200.0 * 2 * math.Pi
		}

		col := pal.muted
		if probing {
			col = pal.accent
		} else if flow != "" {
			col, _ = pal.flowColor(flow)
		}

		mid := r.Y + r.H*0.5
		padX := float32(6)
		spanW := r.W - padX*2
		ampScale := float64(r.H) * 0.24
		if ampScale < 4.5 {
			ampScale = 4.5
		}
		if ampScale > 18 {
			ampScale = 18
		}

		// Untested calm horizon
		if flow == "" && !probing {
			var path ui.Path
			path.Cap(ui.RoundCap)
			path.MoveTo(r.X+padX, mid)
			path.LineTo(r.X+r.W-padX, mid)
			path.Dash(0, 3, 6)
			p.StrokePath(&path, 1.5, withAlpha(pal.muted, 95))
			return
		}

		// Dead route: flat muted bar with a subtle stop break
		if flow == score.FlowDead && !probing {
			var p1, p2 ui.Path
			p1.Cap(ui.RoundCap)
			p2.Cap(ui.RoundCap)
			p1.MoveTo(r.X+padX, mid)
			p1.LineTo(r.X+padX+spanW*0.42, mid)
			p2.MoveTo(r.X+padX+spanW*0.58, mid)
			p2.LineTo(r.X+r.W-padX, mid)
			p.StrokePath(&p1, 1.8, withAlpha(pal.red, 140))
			p.StrokePath(&p2, 1.8, withAlpha(pal.red, 140))
			p.Fill(ui.Rect{X: r.X + r.W/2 - 2.5, Y: mid - 2.5, W: 5, H: 5}, withAlpha(pal.red, 160), 2.5)
			return
		}

		// Soft ambient glow behind hero-sized canvases
		if r.H >= 56 {
			p.FillRadialGradient(r, ui.RadialGradient{
				Center: ui.Point{X: 0.5, Y: 0.5},
				Radius: r.W * 0.45,
				Oklab:  true,
				Stops: []ui.GradientStop{
					{Color: withAlpha(col, 32), At: 0},
					{Color: ui.Transparent, At: 1},
				},
			}, 12)
		}

		// Subtle choke zone tint on right half for narrow/stalled uplink ("细水还行，大流会堵")
		if flow == score.FlowNarrow && !probing && r.H >= 48 {
			chokeRect := ui.Rect{X: r.X + padX + spanW*0.56, Y: r.Y + r.H*0.2, W: spanW * 0.44, H: r.H * 0.6}
			p.FillGradient(chokeRect, ui.LinearGradient{
				From:  ui.Transparent,
				To:    withAlpha(pal.amber, 28),
				Angle: 90,
			}, 8)
		}

		steps := int(spanW / 3.5)
		if steps < 36 {
			steps = 36
		}
		if steps > 120 {
			steps = 120
		}

		for layer := 0; layer < 2; layer++ {
			var path ui.Path
			path.Cap(ui.RoundCap)
			penDown := false

			strokeW := float32(2.3)
			alpha := uint8(235)
			if r.H < 40 {
				strokeW = 2.0
			}
			if layer == 1 {
				strokeW = 1.35
				alpha = 88
			}

			for i := 0; i <= steps; i++ {
				u := float64(i) / float64(steps)
				x := r.X + padX + float32(u)*spanW
				env := math.Sin(u * math.Pi)
				// Keep gentle edge presence even near start/end
				env = 0.25 + 0.75*env

				var y float32
				switch {
				case probing:
					w1 := math.Sin(u*11.0-phase*1.6+float64(layer)*1.2) * ampScale * 0.72 * env
					y = mid + float32(w1)

				case flow == score.FlowSmooth:
					// Graceful serene dual fluid wave
					w1 := math.Sin(u*7.5-phase+float64(layer)*1.3) * ampScale * (0.78 + float64(layer)*0.18) * env
					y = mid + float32(w1)

				case flow == score.FlowNarrow:
					// Wide & smooth on left (light web), visibly pinched/choked flat on right (heavy uplink)
					squeeze := 1.0
					if u > 0.44 {
						squeeze = math.Max(0.10, 1.0-(u-0.44)*2.0)
					}
					sep := ampScale * 0.58 * squeeze
					if layer == 0 {
						sep = -sep
					}
					ripple := math.Sin(u*8.5-phase) * ampScale * 0.35 * squeeze
					chokeJitter := 0.0
					if u > 0.54 {
						chokeJitter = math.Sin(u*48.0-phase*2.2) * (ampScale * 0.14)
					}
					y = mid + float32(sep+ripple+chokeJitter)

				case flow == score.FlowChoppy:
					// Turbulent irregular multi-harmonic wave
					w1 := math.Sin(u*13.0-phase*1.5+float64(layer)*0.9) * ampScale * 0.55
					w2 := math.Sin(u*33.0+phase*2.1) * ampScale * 0.42
					y = mid + float32((w1+w2)*env)

				case flow == score.FlowBroken:
					// Fractures cleanly in the center to signify idle disconnect / blackhole
					if u > 0.40 && u < 0.60 {
						penDown = false
						continue
					}
					w1 := math.Sin(u*9.5-phase+float64(layer)*1.1) * ampScale * 0.62 * env
					y = mid + float32(w1)
				}

				if !penDown {
					path.MoveTo(x, y)
					penDown = true
				} else {
					path.LineTo(x, y)
				}
			}

			p.StrokePath(&path, strokeW, withAlpha(col, alpha))
		}

		// For broken flow, draw subtle broken-link dashes inside the central gap
		if flow == score.FlowBroken && !probing {
			var gap ui.Path
			gap.Cap(ui.RoundCap)
			gap.MoveTo(r.X+padX+spanW*0.44, mid)
			gap.LineTo(r.X+padX+spanW*0.56, mid)
			gap.Dash(0, 3, 4)
			p.StrokePath(&gap, 1.5, withAlpha(col, 110))
		}
	})
}

// accentButton renders a cohesive Flow-Teal primary CTA button matching the 澄流 palette.
func accentButton(c *ui.Context, pal palette, key, label string, disabled bool) bool {
	return accentIconButton(c, pal, key, nil, label, disabled)
}

func accentIconButton(c *ui.Context, pal palette, key string, icon *ui.SVG, label string, disabled bool) bool {
	el := ui.Row(c.Key(key)).Height(32).Radius(9).Padding(0, 14).AlignItems(ui.Center).Justify(ui.Center).Gap(6)
	if !disabled {
		el = el.Cursor(ui.CursorPointer)
	}
	bg := pal.accent
	fg := ui.RGB(255, 255, 255)
	if pal.dark {
		fg = ui.RGB(10, 22, 24)
	}
	if disabled {
		bg = withAlpha(pal.accent, 90)
	} else if el.Hovered() {
		bg = withAlpha(pal.accent, 225)
	}
	el.Background(bg).Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Width(13.5).Height(13.5).TextColor(fg)
		}
		if label != "" {
			ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(fg)
		}
	})
	return !disabled && el.Clicked()
}

// heroBreathWave renders a serene breathing water horizon for welcome & idle watch canvases.
func heroBreathWave(c *ui.Context, pal palette, height float32) {
	ui.Box(c).Width(360).Height(height).Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W < 20 {
			return
		}
		p.AnimationFrame()
		phase := float64(p.Now().UnixMilli()%4200) / 4200.0 * 2 * math.Pi
		mid := r.Y + r.H*0.5
		amp := float64(r.H) * 0.25
		if amp > 18 {
			amp = 18
		}
		for layer := 0; layer < 2; layer++ {
			var path ui.Path
			path.Cap(ui.RoundCap)
			for i := 0; i <= 72; i++ {
				u := float64(i) / 72.0
				x := r.X + 16 + float32(u)*(r.W-32)
				env := math.Sin(u * math.Pi)
				y := mid + float32(math.Sin(u*7.0-phase+float64(layer)*1.3)*amp*env)
				if i == 0 {
					path.MoveTo(x, y)
				} else {
					path.LineTo(x, y)
				}
			}
			alpha := uint8(200)
			w := float32(2.2)
			if layer == 1 {
				alpha = 72
				w = 1.5
			}
			p.StrokePath(&path, w, withAlpha(pal.accent, alpha))
		}
	})
}

// feelBar renders one clean, tactile visual ruler for the Deep-Dive Drawer (zero box clutter).
func feelBar(c *ui.Context, pal palette, f score.FeelMetric) {
	fg, _ := pal.levelColors(f.Level)
	ratio := float32(f.Pct) / 100.0
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}

	ui.Column(c).Gap(6).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
				ui.Text(c, f.Label).FontSize(12.5).FontWeight(600).TextColor(pal.text)
				ui.Text(c, "· "+f.Anchor).FontSize(12).FontWeight(500).TextColor(fg)
			})
			if f.Detail != "" {
				ui.Text(c, f.Detail).FontSize(11).TextColor(pal.muted).Ellipsis("…")
			}
		})
		ui.Box(c).Height(6).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, pal.surfaceAlt, 3)
			if ratio > 0 {
				fillW := r.W * ratio
				if fillW < 6 {
					fillW = 6
				}
				p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: fillW, H: r.H}, ui.LinearGradient{
					From:  withAlpha(fg, 175),
					To:    fg,
					Angle: 90,
					Oklab: true,
				}, 3)
			}
		})
	})
}

// multiTrackTimeline renders a sleek, wide hydrology curve for one watched route in the 守线 view.
func multiTrackTimeline(c *ui.Context, pal palette, samples []types.MonitorSample, win MonitorWindow, m IntervalMetrics, height float32) {
	var filtered []types.MonitorSample
	if len(samples) > 0 {
		if d := win.Duration(); d > 0 {
			cutoff := samples[len(samples)-1].Timestamp.Add(-d)
			for _, s := range samples {
				if !s.Timestamp.Before(cutoff) {
					filtered = append(filtered, s)
				}
			}
		} else {
			filtered = samples
		}
	}

	ui.Box(c).Height(height).Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W < 20 || r.H < 16 {
			return
		}
		if len(filtered) == 0 {
			// Gentle waiting horizon
			mid := r.Y + r.H*0.55
			var path ui.Path
			path.MoveTo(r.X+4, mid)
			path.LineTo(r.X+r.W-4, mid)
			path.Dash(0, 3, 6)
			p.StrokePath(&path, 1.4, withAlpha(pal.muted, 90))
			return
		}

		padX := float32(4)
		padY := float32(7)
		iw := r.W - padX*2
		ih := r.H - padY*2

		maxY := float32(math.Max(float64(m.MaxMs), 280)) * 1.18
		toY := func(ms int64) float32 {
			frac := float32(ms) / maxY
			if frac > 1 {
				frac = 1
			}
			if frac < 0.04 {
				frac = 0.04
			}
			return r.Y + padY + ih*(1-frac)
		}

		// Subtle horizontal average reference line
		if m.AvgMs > 0 {
			yAvg := toY(m.AvgMs)
			var ref ui.Path
			ref.MoveTo(r.X+padX, yAvg)
			ref.LineTo(r.X+r.W-padX, yAvg)
			ref.Dash(0, 4, 5)
			p.StrokePath(&ref, 1, withAlpha(pal.muted, 75))
		}

		lineCol := pal.green
		if m.Uptime < 0.85 {
			lineCol = pal.red
		} else if m.Uptime < 0.96 || m.P95Ms >= 950 {
			lineCol = pal.amber
		}

		n := len(filtered)
		if n == 1 {
			s := filtered[0]
			cx := r.X + r.W - padX - 6
			cy := toY(s.TotalMs)
			if !s.OK {
				cy = r.Y + padY + 4
				p.Fill(ui.Rect{X: cx - 3, Y: cy - 3, W: 6, H: 6}, pal.red, 3)
			} else {
				p.Fill(ui.Rect{X: cx - 3, Y: cy - 3, W: 6, H: 6}, lineCol, 3)
			}
			return
		}

		// Plot smooth Bézier segments + soft gradient area fill
		stepX := iw / float32(n-1)
		var stroke ui.Path
		stroke.Cap(ui.RoundCap)
		var area ui.Path

		hasPrev := false
		var prevX, prevY float32
		var segStartX float32

		closeArea := func(endX float32) {
			if !hasPrev {
				return
			}
			area.LineTo(endX, r.Y+r.H-padY)
			area.LineTo(segStartX, r.Y+r.H-padY)
			area.Close()
			p.FillPathGradient(&area, ui.LinearGradient{
				From:  withAlpha(lineCol, 52),
				To:    ui.Transparent,
				Angle: 180,
			})
			area.Reset()
		}

		for i, s := range filtered {
			x := r.X + padX + float32(i)*stepX
			if !s.OK {
				closeArea(prevX)
				hasPrev = false
				// Crisp crimson anomaly pin
				p.Fill(ui.Rect{X: x - 1.5, Y: r.Y + padY, W: 3, H: ih}, withAlpha(pal.red, 170), 1.5)
				p.Fill(ui.Rect{X: x - 3.2, Y: r.Y + padY - 1, W: 6.4, H: 6.4}, pal.red, 3.2)
				continue
			}
			y := toY(s.TotalMs)
			if !hasPrev {
				stroke.MoveTo(x, y)
				area.MoveTo(x, y)
				segStartX = x
			} else {
				cx := (prevX + x) * 0.5
				stroke.CubeTo(cx, prevY, cx, y, x, y)
				area.CubeTo(cx, prevY, cx, y, x, y)
			}
			if s.Stalled || s.TotalMs >= 900 {
				p.Fill(ui.Rect{X: x - 2.8, Y: y - 2.8, W: 5.6, H: 5.6}, pal.amber, 2.8)
			}
			prevX, prevY = x, y
			hasPrev = true
		}
		if hasPrev {
			closeArea(prevX)
			// Live tip dot on the newest sample
			p.Fill(ui.Rect{X: prevX - 3, Y: prevY - 3, W: 6, H: 6}, lineCol, 3)
		}
		p.StrokePath(&stroke, 2.0, lineCol)
	})
}

// stageWaterfall renders a stacked Dial -> TLS -> TTFB bar inside expandable technical details.
func stageWaterfall(c *ui.Context, pal palette, dialMs, tlsMs, ttfbMs int64) {
	total := dialMs + tlsMs + ttfbMs
	if total <= 0 {
		total = 1
	}
	dFrac := float32(dialMs) / float32(total)
	tFrac := float32(tlsMs) / float32(total)

	ui.Column(c).Gap(7).Children(func() {
		ui.Box(c).Height(8).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, pal.surfaceAlt, 4)
			w1 := r.W * dFrac
			w2 := r.W * tFrac
			w3 := r.W - w1 - w2
			if w1 > 1 {
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: w1 - 1, H: r.H}, pal.sky, 3)
			}
			if w2 > 1 {
				p.Fill(ui.Rect{X: r.X + w1, Y: r.Y, W: w2 - 1, H: r.H}, pal.violet, 2)
			}
			if w3 > 1 {
				p.Fill(ui.Rect{X: r.X + w1 + w2, Y: r.Y, W: w3, H: r.H}, pal.green, 3)
			}
		})
		ui.Row(c).Gap(14).Wrap().Children(func() {
			legendDot(c, pal, pal.sky, fmt.Sprintf("代理握手 %dms", dialMs))
			legendDot(c, pal, pal.violet, fmt.Sprintf("TLS %dms", tlsMs))
			legendDot(c, pal, pal.green, fmt.Sprintf("首字节 %dms", ttfbMs))
		})
	})
}

func legendDot(c *ui.Context, pal palette, col ui.Color, label string) {
	ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
		ui.Box(c).Width(7).Height(7).Background(col).Radius(3.5)
		ui.Text(c, label).FontSize(11).TextColor(pal.muted)
	})
}

// heartbeatBarChart draws the two-phase active + post-idle heartbeat bars inside technical details.
func heartbeatBarChart(c *ui.Context, pal palette, beats []types.HeartbeatSample) {
	if len(beats) == 0 {
		ui.Text(c, "暂无心跳数据").FontSize(11.5).TextColor(pal.muted)
		return
	}
	maxRTT := int64(150)
	for _, b := range beats {
		if b.RTTMs > maxRTT {
			maxRTT = b.RTTMs
		}
	}
	ui.Row(c).Height(62).Gap(6).AlignItems(ui.End).Children(func() {
		for _, b := range beats {
			col := pal.green
			if !b.OK {
				col = pal.red
			} else if b.IsPostIdle {
				col = pal.sky
			} else if b.RTTMs > 500 {
				col = pal.amber
			}
			ratio := float32(1.0)
			if b.OK {
				ratio = float32(b.RTTMs) / float32(maxRTT)
				if ratio < 0.18 {
					ratio = 0.18
				}
			}
			tip := fmt.Sprintf("第 %d 次 (%.1fs): %dms", b.Seq, b.ElapsedSec, b.RTTMs)
			if b.IsPostIdle {
				tip = "【静默后恢复】" + tip
			}
			if !b.OK {
				tip = fmt.Sprintf("第 %d 次断开 (%.1fs): %s", b.Seq, b.ElapsedSec, b.Error)
			}
			ui.Column(c).Grow(1).AlignItems(ui.Center).Gap(3).Tooltip(tip).Children(func() {
				if b.OK {
					ui.Textf(c, "%d", b.RTTMs).FontSize(9.5).FontWeight(600).TextColor(col)
				} else {
					ui.Text(c, "断").FontSize(9.5).FontWeight(600).TextColor(col)
				}
				ui.Box(c).Height(34 * ratio).Width(16).Background(col).Radius(4)
				if b.IsPostIdle {
					ui.Textf(c, "静%.0fs", b.ElapsedSec).FontSize(9).TextColor(pal.sky)
				} else {
					ui.Textf(c, "%.0fs", b.ElapsedSec).FontSize(9).TextColor(pal.muted)
				}
			})
		}
	})
}

func checkRow(c *ui.Context, pal palette, label string, tested, ok bool, detail string) {
	col := pal.muted
	ic := svgCircleMinus
	if tested {
		if ok {
			col = pal.green
			ic = svgCircleCheck
		} else {
			col = pal.red
			ic = svgCircleX
		}
	}
	ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, ic).Width(13.5).Height(13.5).TextColor(col)
		ui.Text(c, label).Width(122).FontSize(11.5).FontWeight(500).TextColor(pal.secondary)
		textCol := pal.muted
		if tested && !ok {
			textCol = col
		}
		if !tested {
			detail = "未开启"
		}
		ui.Text(c, detail).Grow(1).FontSize(11.5).TextColor(textCol).Ellipsis("…")
	})
}

func miniStat(c *ui.Context, pal palette, label, val, sub string) {
	ui.Column(c).Grow(1).Gap(2).Children(func() {
		ui.Text(c, label).FontSize(10.5).TextColor(pal.muted)
		ui.Text(c, val).FontSize(13).Bold().TextColor(pal.text)
		if sub != "" {
			ui.Text(c, sub).FontSize(10).TextColor(pal.muted).Ellipsis("…")
		}
	})
}
