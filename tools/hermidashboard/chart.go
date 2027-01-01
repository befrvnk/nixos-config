package hermidashboard

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	chartWidth     = 360
	chartHeight    = 116
	hwChartWidth   = 540
	hwChartHeight  = 132
	chartPadLeft   = 30.0
	chartPadRight  = 6.0
	chartPadTop    = 10.0
	chartPadBottom = 20.0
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
	PlotRight   string
	PlotY       string
	PlotW       string
	PlotH       string
	PlotBottom  string
	AxisLabelX  string
	XMidX       string
	XAxisY      string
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
	return buildChartViewSized(series, ideal, mode, chartWidth, chartHeight)
}

func buildChartViewSized(series *SeriesSummary, ideal *MetricRange, mode string, width, height int) *ChartView {
	if series == nil || len(series.Points) == 0 {
		return nil
	}
	plotW := float64(width) - chartPadLeft - chartPadRight
	plotH := float64(height) - chartPadTop - chartPadBottom

	var yMin, yMax float64
	ticks := make([]ChartTick, 0, 5)
	switch mode {
	case "moisture", "percent":
		yMin, yMax = 0, 100
		for _, v := range []float64{0, 25, 50, 75, 100} {
			ticks = append(ticks, ChartTick{
				Y:     fmt1(chartMapY(v, yMin, yMax, plotH)),
				Label: fmt.Sprintf("%.0f%%", v),
			})
		}
	case "cpu_temp":
		yMin, yMax = 30, 70
		if series.Min-3 < yMin {
			yMin = math.Max(0, math.Floor((series.Min-3)/5)*5)
		}
		if series.Max+3 > yMax {
			yMax = math.Ceil((series.Max+3)/5) * 5
		}
		step := math.Ceil((yMax-yMin)/4/5) * 5
		if step < 5 {
			step = 5
		}
		yMax = yMin + step*4
		for i := 0; i <= 4; i++ {
			v := yMin + float64(i)*step
			ticks = append(ticks, ChartTick{
				Y:     fmt1(chartMapY(v, yMin, yMax, plotH)),
				Label: fmt.Sprintf("%.0f°", v),
			})
		}
	case "load":
		yMin = 0
		maxRef := math.Max(1.0, series.Max*1.15)
		step := 0.0
		for _, cand := range []float64{0.25, 0.5, 1, 1.5, 2, 2.5, 5, 10} {
			if cand*4 >= maxRef {
				step = cand
				break
			}
		}
		if step == 0 {
			step = math.Ceil(maxRef/4/5) * 5
		}
		yMax = step * 4
		for i := 0; i <= 4; i++ {
			v := float64(i) * step
			ticks = append(ticks, ChartTick{
				Y:     fmt1(chartMapY(v, yMin, yMax, plotH)),
				Label: strconv.FormatFloat(v, 'f', -1, 64),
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
				Y:     fmt1(chartMapY(v, yMin, yMax, plotH)),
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
				Y:     fmt1(chartMapY(v, yMin, yMax, plotH)),
				Label: fmt.Sprintf("%.0f°", v),
			})
		}
	}

	xLeft, xMid, xRight := chartXLabels(series.SpanLabel)
	cv := &ChartView{
		Width:      width,
		Height:     height,
		PlotX:      fmt1(chartPadLeft),
		PlotRight:  fmt1(chartPadLeft + plotW),
		PlotY:      fmt1(chartPadTop),
		PlotW:      fmt1(plotW),
		PlotH:      fmt1(plotH),
		PlotBottom: fmt1(chartPadTop + plotH),
		AxisLabelX: fmt1(chartPadLeft - 4.0),
		XMidX:      fmt1(chartPadLeft + plotW/2),
		XAxisY:     fmt1(float64(height) - 6.0),
		YTicks:     ticks,
		XLeft:      xLeft,
		XMid:       xMid,
		XRight:     xRight,
		SpanLabel:  series.SpanLabel,
	}
	switch mode {
	case "moisture", "percent":
		cv.MinLabel = fmt.Sprintf("%.1f%%", series.Min)
		cv.MaxLabel = fmt.Sprintf("%.1f%%", series.Max)
	case "load":
		cv.MinLabel = fmt.Sprintf("%.2f", series.Min)
		cv.MaxLabel = fmt.Sprintf("%.2f", series.Max)
	case "light":
		cv.MinLabel = fmt.Sprintf("%.0f lx", series.Min)
		cv.MaxLabel = fmt.Sprintf("%.0f lx", series.Max)
	default:
		cv.MinLabel = fmt.Sprintf("%.1f °C", series.Min)
		cv.MaxLabel = fmt.Sprintf("%.1f °C", series.Max)
	}

	if ideal != nil {
		top := chartMapY(clampVal(ideal.Max, yMin, yMax), yMin, yMax, plotH)
		bot := chartMapY(clampVal(ideal.Min, yMin, yMax), yMin, yMax, plotH)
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

	baseline := chartPadTop + plotH
	var lineBuf strings.Builder
	var areaBuf strings.Builder
	var firstX, lastX, lastY float64

	for i, pt := range series.Points {
		var x float64
		if span > 0 {
			frac := clampVal(float64(pt.Timestamp-winStart)/span, 0, 1)
			x = chartPadLeft + frac*plotW
		} else {
			x = chartPadLeft + plotW
		}
		y := chartMapY(clampVal(pt.Value, yMin, yMax), yMin, yMax, plotH)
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

func chartMapY(v, yMin, yMax, plotH float64) float64 {
	if yMax <= yMin {
		return chartPadTop + plotH/2
	}
	frac := clampVal((v-yMin)/(yMax-yMin), 0, 1)
	return chartPadTop + (1-frac)*plotH
}

func chartXLabels(span string) (string, string, string) {
	switch span {
	case "1h":
		return "1h ago", "30m ago", "now"
	case "6h":
		return "6h ago", "3h ago", "now"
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
