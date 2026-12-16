package uiapp

import (
	"embed"

	"github.com/egoist/mygo/ui"
)

// Vector icon assets stored as standalone SVG files under assets/icons/ and
// bundled into the binary via Go embed.FS.
//
// Credit & License (assets/icons/line/ & assets/icons/duotone/):
//   Kubai Icons — https://github.com/kubai087/kubai-icons
//   Copyright (c) 2026 Kubai087 and the Kubai Icons contributors
//   Licensed under the MIT License (see assets/icons/LICENSE-ICONS).
//
//go:embed assets/icons/line/*.svg assets/icons/duotone/*.svg assets/icons/tray/*.svg
var iconAssets embed.FS

var allKubaiIcons = map[string]*ui.SVG{}

func mustLoadIcon(relPath string) *ui.SVG {
	data, err := iconAssets.ReadFile("assets/icons/" + relPath)
	if err != nil {
		panic("uiapp: failed to read icon asset " + relPath + ": " + err.Error())
	}
	s := ui.MustParseSVG(data)
	allKubaiIcons[relPath] = s
	return s
}

var (
	// Core actions & chrome (kubai-line)
	svgPlus         = mustLoadIcon("line/plus.svg")
	svgClose        = mustLoadIcon("line/x.svg")
	svgHistory      = mustLoadIcon("line/history.svg")
	svgSettings     = mustLoadIcon("line/settings.svg")
	svgFilter       = mustLoadIcon("line/filter.svg")
	svgSliders      = mustLoadIcon("line/sliders.svg")
	svgStarOutline  = mustLoadIcon("line/star.svg")
	svgStarSolid    = mustLoadIcon("line/star-fill.svg")
	svgCompare      = mustLoadIcon("line/columns-2.svg")
	svgPlay         = mustLoadIcon("line/play-fill.svg")
	svgPause        = mustLoadIcon("line/pause-fill.svg")
	svgStop         = mustLoadIcon("line/stop-fill.svg")
	svgCopy         = mustLoadIcon("line/copy.svg")
	svgRefresh      = mustLoadIcon("line/rotate-cw.svg")
	svgReset        = mustLoadIcon("line/rotate-ccw.svg")
	svgChevronDown  = mustLoadIcon("line/chevron-down.svg")
	svgChevronUp    = mustLoadIcon("line/chevron-up.svg")
	svgChevronRight = mustLoadIcon("line/chevron-right.svg")
	svgBack         = mustLoadIcon("line/arrow-left.svg")
	svgDownload     = mustLoadIcon("line/download.svg")
	svgTrash        = mustLoadIcon("line/trash.svg")

	// Navigation, sources & export (kubai-line)
	svgCompass    = mustLoadIcon("line/compass.svg")
	svgActivity   = mustLoadIcon("line/activity.svg")
	svgFolderPlus = mustLoadIcon("line/folder-plus.svg")
	svgFolderOpen = mustLoadIcon("line/folder-open.svg")
	svgLink       = mustLoadIcon("line/link.svg")
	svgClipboard  = mustLoadIcon("line/clipboard-paste.svg")
	svgFileText   = mustLoadIcon("line/file-text.svg")
	svgFileCode   = mustLoadIcon("line/file-code.svg")
	svgLayers     = mustLoadIcon("line/layers.svg")
	svgListChecks = mustLoadIcon("line/list-checks.svg")

	// Probe depth & status semantics (kubai-line)
	svgZap          = mustLoadIcon("line/zap.svg")
	svgGauge        = mustLoadIcon("line/gauge.svg")
	svgClock        = mustLoadIcon("line/clock.svg")
	svgRadar        = mustLoadIcon("line/radar.svg")
	svgCheck        = mustLoadIcon("line/check.svg")
	svgCircleCheck  = mustLoadIcon("line/circle-check.svg")
	svgCircleX      = mustLoadIcon("line/circle-x.svg")
	svgCircleMinus  = mustLoadIcon("line/circle-minus.svg")
	svgCircleDashed = mustLoadIcon("line/circle-dashed.svg")
	svgAlert        = mustLoadIcon("line/triangle-alert.svg")
	svgShieldCheck  = mustLoadIcon("line/shield-check.svg")
	svgCrown        = mustLoadIcon("line/crown-fill.svg")
	svgSparkles     = mustLoadIcon("line/sparkles.svg")
	svgGlobe        = mustLoadIcon("line/globe.svg")
	svgCpu          = mustLoadIcon("line/cpu.svg")
	svgSun          = mustLoadIcon("line/sun.svg")
	svgMoon         = mustLoadIcon("line/moon.svg")
	svgSunMoon      = mustLoadIcon("line/sun-moon.svg")
	svgPanelRight   = mustLoadIcon("line/panel-right.svg")

	// Real-world scenario cards (kubai-duotone mono)
	svgWeb      = mustLoadIcon("duotone/globe.svg")
	svgAI       = mustLoadIcon("duotone/sparkles.svg")
	svgTerminal = mustLoadIcon("duotone/terminal.svg")
	svgVideo    = mustLoadIcon("duotone/video.svg")
)

func scenarioIcon(id string) *ui.SVG {
	switch id {
	case "web":
		return svgWeb
	case "ai":
		return svgAI
	case "ssh":
		return svgTerminal
	default:
		return svgVideo
	}
}

func probeModeIcon(modeIdx int) *ui.SVG {
	switch modeIdx {
	case 0:
		return svgZap
	case 2:
		return svgClock
	default:
		return svgGauge
	}
}
