package hermidashboard

import (
	"fmt"
	"math"
	"strings"
)

const (
	chartWidth     = 360
	chartHeight    = 116
	chartPadLeft   = 36.0
	chartPadRight  = 10.0
	chartPadTop    = 10.0
	chartPadBottom = 20.0
	chartPlotW     = chartWidth - chartPadLeft - chartPadRight
	chartPlotH     = chartHeight - chartPadTop - chartPadBottom
)

// ChartTick describes one horizontal Y-axis gridline and label.
type ChartTick struct {
	Y     string
	Label string
}

// ChartView holds precomputed SSR SVG geometry for a sensor trend chart.
type ChartView struct {
	Width       int
	Height      int
	PlotX       string
	PlotY       string
	PlotW       string
	PlotH       string
	PlotBottom  string
	HasIdeal    bool
	IdealY      string
	IdealH      string
	LinePoints  string
	AreaPoints  string
	SinglePoint bool
	LastX       string
	LastY       string
	GuideY      string
	YTicks      []ChartTick
	XLeft       string
	XMid        string
	XRight      string
	SpanLabel   string
	MinLabel    string
	MaxLabel    string
}

func buildChartView(series *SeriesSummary, ideal *MetricRange, mode string) *ChartView {
	if series == nil || len(series.Points) == 0 {
		return nil
	}

	var yMin, yMax float64
	ticks := make([]ChartTick, 0, 5)
	switch mode {
	case "moisture":
		yMin, yMax = 0, 100
		for _, v := range []float64{0, 25, 50, 75, 100} {
			ticks = append(ticks, ChartTick{
				Y:     fmt1(chartMapY(v, yMin, yMax)),
				Label: fmt.Sprintf("%.0f%%", v),
			})
		}
	case "light":
		yMin = 0
		maxRef := series.Max
		if ideal != nil && ideal.Max > maxRef {
			maxRef = ideal.Max
		}
		maxRef *= 1.1
		if maxRef < 1000 {
			maxRef = 1000
		}
		step := 0.0
		for _, cand := range []float64{50, 100, 250, 500, 1000, 1500, 2000, 2500, 5000, 10000, 25000} {
			if cand*4 >= maxRef {
				step = cand
				break
			}
		}
		if step == 0 {
			step = math.Ceil(maxRef/4/10000) * 10000
		}
		yMax = step * 4
		for i := 0; i <= 4; i++ {
			v := float64(i) * step
			ticks = append(ticks, ChartTick{
				Y:     fmt1(chartMapY(v, yMin, yMax)),
				Label: formatLuxTick(v),
			})
		}
	default:
		yMin, yMax = 14, 30
		if ideal != nil {
			yMin = ideal.Min - 4
			yMax = ideal.Max + 3
		}
		if series.Min-1 < yMin {
			yMin = series.Min - 1
		}
		if series.Max+1 > yMax {
			yMax = series.Max + 1
		}
		yMin = math.Floor(yMin)
		yMax = math.Ceil(yMax)
		step := math.Ceil((yMax - yMin) / 4)
		if step < 1 {
			step = 1
		}
		yMax = yMin + step*4
		for i := 0; i <= 4; i++ {
			v := yMin + float64(i)*step
			ticks = append(ticks, ChartTick{
				Y:     fmt1(chartMapY(v, yMin, yMax)),
				Label: fmt.Sprintf("%.0f°", v),
			})
		}
	}

	xLeft, xMid, xRight := chartXLabels(series.SpanLabel)
	cv := &ChartView{
		Width:      chartWidth,
		Height:     chartHeight,
		PlotX:      fmt1(chartPadLeft),
		PlotY:      fmt1(chartPadTop),
		PlotW:      fmt1(chartPlotW),
		PlotH:      fmt1(chartPlotH),
		PlotBottom: fmt1(chartPadTop + chartPlotH),
		YTicks:     ticks,
		XLeft:      xLeft,
		XMid:       xMid,
		XRight:     xRight,
		SpanLabel:  series.SpanLabel,
	}
	switch mode {
	case "moisture":
		cv.MinLabel = fmt.Sprintf("%.1f%%", series.Min)
		cv.MaxLabel = fmt.Sprintf("%.1f%%", series.Max)
	case "light":
		cv.MinLabel = fmt.Sprintf("%.0f lx", series.Min)
		cv.MaxLabel = fmt.Sprintf("%.0f lx", series.Max)
	default:
		cv.MinLabel = fmt.Sprintf("%.1f °C", series.Min)
		cv.MaxLabel = fmt.Sprintf("%.1f °C", series.Max)
	}

	if ideal != nil {
		top := chartMapY(clampVal(ideal.Max, yMin, yMax), yMin, yMax)
		bot := chartMapY(clampVal(ideal.Min, yMin, yMax), yMin, yMax)
		if bot > top {
			cv.HasIdeal = true
			cv.IdealY = fmt1(top)
			cv.IdealH = fmt1(bot - top)
		}
	}

	winStart := series.WindowStart
	winEnd := series.WindowEnd
	if winEnd <= winStart {
		winStart = series.Points[0].Timestamp
		winEnd = series.Points[len(series.Points)-1].Timestamp
	}
	span := float64(winEnd - winStart)

	baseline := chartPadTop + chartPlotH
	var lineBuf strings.Builder
	var areaBuf strings.Builder
	var firstX, lastX, lastY float64

	for i, pt := range series.Points {
		var x float64
		if span > 0 {
			frac := clampVal(float64(pt.Timestamp-winStart)/span, 0, 1)
			x = chartPadLeft + frac*chartPlotW
		} else {
			x = chartPadLeft + chartPlotW
		}
		y := chartMapY(clampVal(pt.Value, yMin, yMax), yMin, yMax)
		if i == 0 {
			firstX = x
		} else {
			lineBuf.WriteByte(' ')
			areaBuf.WriteByte(' ')
		}
		_, _ = fmt.Fprintf(&lineBuf, "%.1f,%.1f", x, y)
		_, _ = fmt.Fprintf(&areaBuf, "%.1f,%.1f", x, y)
		lastX, lastY = x, y
	}

	cv.LastX = fmt1(lastX)
	cv.LastY = fmt1(lastY)

	if len(series.Points) == 1 {
		cv.SinglePoint = true
		cv.GuideY = fmt1(lastY)
	} else {
		cv.LinePoints = lineBuf.String()
		cv.AreaPoints = fmt.Sprintf("%.1f,%.1f %s %.1f,%.1f", firstX, baseline, areaBuf.String(), lastX, baseline)
	}

	return cv
}

func chartMapY(v, yMin, yMax float64) float64 {
	if yMax <= yMin {
		return chartPadTop + chartPlotH/2
	}
	frac := clampVal((v-yMin)/(yMax-yMin), 0, 1)
	return chartPadTop + (1-frac)*chartPlotH
}

func chartXLabels(span string) (string, string, string) {
	switch span {
	case "30d":
		return "30d ago", "15d ago", "now"
	case "7d":
		return "7d ago", "3d ago", "now"
	default:
		return "24h ago", "12h ago", "now"
	}
}

func clampVal(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func formatLuxTick(v float64) string {
	if v >= 1000 {
		if math.Mod(v, 1000) == 0 {
			return fmt.Sprintf("%.0fk", v/1000)
		}
		return fmt.Sprintf("%.1fk", v/1000)
	}
	return fmt.Sprintf("%.0f", v)
}

func fmt1(v float64) string {
	return fmt.Sprintf("%.1f", v)
}
