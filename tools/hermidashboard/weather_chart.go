package hermidashboard

import (
	"fmt"
	"html/template"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// WeatherPlotBand marks a vertical shaded span (such as nighttime) on the forecast chart.
type WeatherPlotBand struct {
	X     string
	Width string
}

// WeatherSunLine marks a sunrise or sunset vertical dashed reference line and label.
type WeatherSunLine struct {
	X      string
	Kind   string
	IconID string
	IconX  string
	TextX  string
	Label  string
	Anchor string
}

// WeatherPointLabel places a weather icon and rounded temperature above the hourly curve.
type WeatherPointLabel struct {
	X        string
	Y        string
	IconID   string
	IconX    string
	IconY    string
	TempText string
	TextY    string
}

// WeatherXTick describes one X-axis hour or midnight weekday boundary label.
type WeatherXTick struct {
	X             string
	Label         string
	IsDayBoundary bool
}

// WeatherDetailedChart holds precomputed SVG geometry for the full-detail weather graph.
type WeatherDetailedChart struct {
	Width       int
	Height      int
	PlotX       string
	PlotY       string
	PlotW       string
	PlotH       string
	PlotBottom  string
	XAxisY      string
	GridLines   []ChartTick
	NightBands  []WeatherPlotBand
	SunLines    []WeatherSunLine
	HasRain     bool
	RainPath    string
	RainLine    string
	TempPath    string
	Annotations []WeatherPointLabel
	XLabels     []WeatherXTick
}

// weatherIconSymbol maps lp-weather-dwd / WMO icon_class names strictly to static
// SVG <symbol> IDs defined in weather-icons-sprite.
func weatherIconSymbol(iconClass string) string {
	switch strings.TrimSpace(iconClass) {
	case "wi-day-sunny", "wi-wmo4680-0":
		return "wx-sun"
	case "wi-night-clear":
		return "wx-moon"
	case "wi-day-sunny-overcast", "wi-day-cloudy", "wi-wmo4680-1", "wi-wmo4680-2":
		return "wx-partly-day"
	case "wi-night-partly-cloudy", "wi-night-cloudy":
		return "wx-partly-night"
	case "wi-wmo4680-3":
		return "wx-cloud"
	case "wi-wmo4680-45", "wi-wmo4680-48":
		return "wx-fog"
	case "wi-wmo4680-51", "wi-wmo4680-52", "wi-wmo4680-53", "wi-wmo4680-54", "wi-wmo4680-55", "wi-wmo4680-56", "wi-wmo4680-57":
		return "wx-drizzle"
	case "wi-wmo4680-61", "wi-wmo4680-62", "wi-wmo4680-63", "wi-wmo4680-64", "wi-wmo4680-65", "wi-wmo4680-66", "wi-wmo4680-67",
		"wi-wmo4680-80", "wi-wmo4680-81", "wi-wmo4680-82":
		return "wx-rain"
	case "wi-wmo4680-71", "wi-wmo4680-72", "wi-wmo4680-73", "wi-wmo4680-74", "wi-wmo4680-75", "wi-wmo4680-76", "wi-wmo4680-77",
		"wi-wmo4680-85", "wi-wmo4680-86":
		return "wx-snow"
	case "wi-wmo4680-95", "wi-wmo4680-96", "wi-wmo4680-99":
		return "wx-storm"
	default:
		return "wx-cloud"
	}
}

func weatherNowPos(cur, overallMin, overallMax int) template.CSS {
	span := overallMax - overallMin
	if span <= 0 {
		return template.CSS("50.0%")
	}
	pct := clampVal(float64(cur-overallMin)/float64(span)*100.0, 0, 100)
	return template.CSS(fmt.Sprintf("%.1f%%", pct))
}

func buildWeatherDetailedChart(w *WeatherPluginData) *WeatherDetailedChart {
	if w == nil || len(w.Hourly) == 0 {
		return nil
	}

	const (
		width  = 560
		height = 216
		padL   = 32.0
		padR   = 16.0
		padT   = 28.0
		padB   = 26.0
	)
	plotW := float64(width) - padL - padR
	plotH := float64(height) - padT - padB
	plotBottom := padT + plotH

	n := len(w.Hourly)
	minT, maxT := w.Hourly[0].Temperature, w.Hourly[0].Temperature
	hasRain := false
	for _, h := range w.Hourly {
		if h.Temperature < minT {
			minT = h.Temperature
		}
		if h.Temperature > maxT {
			maxT = h.Temperature
		}
		if h.PrecipitationProbability > 0 {
			hasRain = true
		}
	}

	rawSpan := float64(maxT - minT)
	if rawSpan < 6 {
		mid := float64(minT+maxT) / 2.0
		minT = int(math.Floor(mid - 3))
		maxT = int(math.Ceil(mid + 3))
		rawSpan = float64(maxT - minT)
	}
	yMin := math.Floor(float64(minT) - rawSpan*0.22)
	yMax := math.Ceil(float64(maxT) + rawSpan*0.42)
	if yMax-yMin < 8 {
		yMax = yMin + 8
	}
	tickStep := math.Ceil((yMax - yMin) / 4.0)
	if tickStep < 1 {
		tickStep = 1
	}
	yMax = yMin + tickStep*4.0

	mapX := func(idx float64) float64 {
		if n <= 1 {
			return padL + plotW/2.0
		}
		return padL + clampVal(idx/float64(n-1), 0, 1)*plotW
	}
	mapTempY := func(val float64) float64 {
		frac := clampVal((val-yMin)/(yMax-yMin), 0, 1)
		return padT + (1-frac)*plotH
	}
	mapRainY := func(pct float64) float64 {
		frac := clampVal(pct/100.0, 0, 1)
		return padT + (1-frac)*plotH
	}

	gridLines := make([]ChartTick, 0, 5)
	for i := 0; i <= 4; i++ {
		v := yMin + float64(i)*tickStep
		gridLines = append(gridLines, ChartTick{
			Y:     fmt1(mapTempY(v)),
			Label: fmt.Sprintf("%.0f°", v),
		})
	}

	tempPts := make([][2]float64, n)
	rainPts := make([][2]float64, n)
	for i, h := range w.Hourly {
		x := mapX(float64(i))
		tempPts[i] = [2]float64{x, mapTempY(float64(h.Temperature))}
		rainPts[i] = [2]float64{x, mapRainY(float64(h.PrecipitationProbability))}
	}

	tempPath := smoothSVGPath(tempPts, padT, plotBottom)
	rainLine := ""
	rainPath := ""
	if hasRain && n > 1 {
		rainLine = smoothSVGPath(rainPts, padT, plotBottom)
		rainPath = fmt.Sprintf("%s L%.1f,%.1f L%.1f,%.1f Z",
			rainLine,
			rainPts[n-1][0], plotBottom,
			rainPts[0][0], plotBottom,
		)
	}

	sunLines, nightBands := buildWeatherSunOverlays(w, padL, plotW, mapX)

	tickIndices := selectWeatherTickIndices(w.Hourly)

	annotations := make([]WeatherPointLabel, 0, len(tickIndices))
	xLabels := make([]WeatherXTick, 0, len(tickIndices))
	for _, i := range tickIndices {
		h := w.Hourly[i]
		px := tempPts[i][0]
		py := tempPts[i][1]

		textY := py - 10.0
		iconY := textY - 26.0
		if iconY < padT+2.0 {
			iconY = padT + 2.0
			textY = iconY + 26.0
		}

		annotations = append(annotations, WeatherPointLabel{
			X:        fmt1(px),
			Y:        fmt1(py),
			IconID:   weatherIconSymbol(h.IconClass),
			IconX:    fmt1(px - 8.5),
			IconY:    fmt1(iconY),
			TempText: fmt.Sprintf("%d°", h.Temperature),
			TextY:    fmt1(textY),
		})

		lbl, isBoundary := weatherXTickLabel(h)
		xLabels = append(xLabels, WeatherXTick{
			X:             fmt1(px),
			Label:         lbl,
			IsDayBoundary: isBoundary,
		})
	}

	return &WeatherDetailedChart{
		Width:       width,
		Height:      height,
		PlotX:       fmt1(padL),
		PlotY:       fmt1(padT),
		PlotW:       fmt1(plotW),
		PlotH:       fmt1(plotH),
		PlotBottom:  fmt1(plotBottom),
		XAxisY:      fmt1(height - 8),
		GridLines:   gridLines,
		NightBands:  nightBands,
		SunLines:    sunLines,
		HasRain:     hasRain && n > 1,
		RainPath:    rainPath,
		RainLine:    rainLine,
		TempPath:    tempPath,
		Annotations: annotations,
		XLabels:     xLabels,
	}
}

func buildWeatherSunOverlays(w *WeatherPluginData, padL, plotW float64, mapX func(float64) float64) ([]WeatherSunLine, []WeatherPlotBand) {
	n := len(w.Hourly)
	if n < 2 || len(w.Daily) == 0 {
		return nil, nil
	}
	startT := strings.TrimSpace(w.Hourly[0].Time)
	endT := strings.TrimSpace(w.Hourly[n-1].Time)
	if len(startT) < 13 || len(endT) < 13 {
		return nil, nil
	}

	type sunEvent struct {
		timeStr string
		kind    string
		iconID  string
		idx     float64
	}
	var events []sunEvent
	timeToIdx := func(iso string) (float64, bool) {
		if len(iso) < 16 {
			return 0, false
		}
		prefix := iso[:13]
		minVal, err := strconv.Atoi(iso[14:16])
		if err != nil {
			minVal = 0
		}
		for i, h := range w.Hourly {
			ht := strings.TrimSpace(h.Time)
			if len(ht) >= 13 && ht[:13] == prefix {
				return float64(i) + float64(minVal)/60.0, true
			}
		}
		return 0, false
	}

	for _, d := range w.Daily {
		if r := strings.TrimSpace(d.Sunrise); r >= startT && r <= endT {
			if idx, ok := timeToIdx(r); ok {
				events = append(events, sunEvent{timeStr: r, kind: "rise", iconID: "wx-sunrise", idx: idx})
			}
		}
		if s := strings.TrimSpace(d.Sunset); s >= startT && s <= endT {
			if idx, ok := timeToIdx(s); ok {
				events = append(events, sunEvent{timeStr: s, kind: "set", iconID: "wx-sunset", idx: idx})
			}
		}
	}
	if len(events) == 0 {
		return nil, nil
	}
	sort.Slice(events, func(i, j int) bool {
		return events[i].timeStr < events[j].timeStr
	})

	maxIdx := float64(n - 1)
	lines := make([]WeatherSunLine, 0, len(events))
	for _, ev := range events {
		x := mapX(ev.idx)
		nearRight := ev.idx > maxIdx*0.80
		anchor := "start"
		iconX := x + 3.0
		textX := x + 18.0
		if nearRight {
			anchor = "end"
			textX = x - 4.0
			iconX = x - 52.0
		}
		lines = append(lines, WeatherSunLine{
			X:      fmt1(x),
			Kind:   ev.kind,
			IconID: ev.iconID,
			IconX:  fmt1(iconX),
			TextX:  fmt1(textX),
			Label:  formatSunClock(ev.timeStr),
			Anchor: anchor,
		})
	}

	var bands []WeatherPlotBand
	plotRight := padL + plotW
	i := 0
	if events[0].kind == "rise" {
		endX := mapX(events[0].idx)
		if endX > padL {
			bands = append(bands, WeatherPlotBand{
				X:     fmt1(padL),
				Width: fmt1(endX - padL),
			})
		}
		i = 1
	}
	for i < len(events) {
		if events[i].kind != "set" {
			i++
			continue
		}
		fromX := mapX(events[i].idx)
		toX := plotRight
		if i+1 < len(events) && events[i+1].kind == "rise" {
			toX = mapX(events[i+1].idx)
			i += 2
		} else {
			i++
		}
		if toX > fromX {
			bands = append(bands, WeatherPlotBand{
				X:     fmt1(fromX),
				Width: fmt1(toX - fromX),
			})
		}
	}

	return lines, bands
}

func selectWeatherTickIndices(entries []WeatherHourlyEntry) []int {
	n := len(entries)
	if n < 7 {
		idx := make([]int, n)
		for i := range entries {
			idx[i] = i
		}
		return idx
	}

	aligned := make([]int, 0, (n+2)/3)
	for i, h := range entries {
		t := strings.TrimSpace(h.Time)
		if len(t) >= 16 && t[10] == 'T' {
			if hour, err := strconv.Atoi(t[11:13]); err == nil && hour%3 == 0 {
				aligned = append(aligned, i)
			}
		}
	}
	if len(aligned) >= 2 {
		return aligned
	}

	fallback := make([]int, 0, (n+2)/3)
	for i := 0; i < n; i += 3 {
		fallback = append(fallback, i)
	}
	return fallback
}

func weatherXTickLabel(h WeatherHourlyEntry) (string, bool) {
	t := strings.TrimSpace(h.Time)
	if len(t) >= 16 && t[11:16] == "00:00" {
		if parsed, err := time.Parse("2006-01-02", t[:10]); err == nil {
			return parsed.Format("Mon"), true
		}
	}
	lbl := strings.TrimSpace(h.Label)
	if lbl != "" {
		return lbl, false
	}
	if len(t) >= 16 {
		return t[11:16], false
	}
	return "", false
}

// smoothSVGPath turns ordered points into a smooth Catmull-Rom cubic Bezier SVG path,
// clamping control points vertically to [minY, maxY] to prevent overshoot.
func smoothSVGPath(pts [][2]float64, minY, maxY float64) string {
	n := len(pts)
	if n == 0 {
		return ""
	}
	if n == 1 {
		return fmt.Sprintf("M%.1f,%.1f", pts[0][0], pts[0][1])
	}
	if n == 2 {
		return fmt.Sprintf("M%.1f,%.1f L%.1f,%.1f", pts[0][0], pts[0][1], pts[1][0], pts[1][1])
	}

	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "M%.1f,%.1f", pts[0][0], pts[0][1])
	for i := 0; i < n-1; i++ {
		p0 := pts[max(0, i-1)]
		p1 := pts[i]
		p2 := pts[i+1]
		p3 := pts[min(n-1, i+2)]

		cp1x := p1[0] + (p2[0]-p0[0])/6.0
		cp1y := clampVal(p1[1]+(p2[1]-p0[1])/6.0, minY, maxY)
		cp2x := p2[0] - (p3[0]-p1[0])/6.0
		cp2y := clampVal(p2[1]-(p3[1]-p1[1])/6.0, minY, maxY)
		_, _ = fmt.Fprintf(&b, " C%.1f,%.1f %.1f,%.1f %.1f,%.1f", cp1x, cp1y, cp2x, cp2y, p2[0], p2[1])
	}
	return b.String()
}
