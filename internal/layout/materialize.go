package layout

import (
	"math"
	"strings"

	"github.com/pyck-ai/bpmnfmt/internal/textmetrics"
)

// annInfo is a text annotation prepared for placement.
type annInfo struct {
	id     string
	prose  bool
	w, h   float64
	anchor string // anchoring node ID ("" = unanchored, parked in prose zone)
	flowID string // set when anchored to a sequence flow
}

// prepareBands computes label-zone, annotation-band and prose-zone heights;
// they feed the vertical gap sizing.
func (cl *compLayout) prepareBands() {
	cl.labelH = make([]float64, len(cl.rows))
	for r, row := range cl.rows {
		max := 0.0
		for _, id := range row {
			n := cl.node(id)
			if (n.Kind.IsEvent() || n.Kind.IsGateway()) && strings.TrimSpace(n.Name) != "" {
				_, h := textmetrics.ExternalBox(n.Name)
				if h+LabelGap > max {
					max = h + LabelGap
				}
			}
		}
		cl.labelH[r] = max
	}

	cl.annBandH = make([]float64, len(cl.rows))
	cl.proseH = 0
	for _, ann := range cl.componentAnnotations() {
		if ann.prose || ann.anchor == "" {
			if ann.h+ProseGap > cl.proseH {
				cl.proseH = ann.h + ProseGap
			}
			continue
		}
		r := cl.rowOf[ann.anchor]
		if ann.h+AnnGap > cl.annBandH[r] {
			cl.annBandH[r] = ann.h + AnnGap
		}
	}
}

// componentAnnotations resolves annotations anchored to nodes (directly or
// via flows) of this component and computes their box sizes.
func (cl *compLayout) componentAnnotations() []*annInfo {
	if cl.anns != nil {
		return cl.anns
	}
	for _, ann := range cl.p.Annotations {
		anchor, flowID := "", ""
		for _, as := range cl.p.Associations {
			other := ""
			switch {
			case as.SourceRef == ann.ID:
				other = as.TargetRef
			case as.TargetRef == ann.ID:
				other = as.SourceRef
			default:
				continue
			}
			if fl := cl.p.FlowByID[other]; fl != nil {
				anchor, flowID = fl.SourceRef, fl.ID
			} else if cl.p.NodeByID[other] != nil {
				anchor = other
			}
			break
		}
		if anchor == "" {
			// Unanchored annotations belong to the first component only.
			if cl.c != cl.g.Components[0] {
				continue
			}
		} else if !cl.c.NodeSet[anchor] {
			continue
		}

		text := strings.TrimSpace(ann.Text)
		lines := textmetrics.Wrap(text, ShortAnnWrap)
		prose := len(lines) > 2 || strings.Contains(text, "\n")
		var w, h float64
		if prose {
			w, h = textmetrics.Box(text, ProseAnnWrap)
			w, h = w+18, h+12
		} else {
			w, h = textmetrics.Box(text, ShortAnnWrap)
			w, h = w+18, h+10
		}
		cl.anns = append(cl.anns, &annInfo{
			id: ann.ID, prose: prose, w: w, h: h, anchor: anchor, flowID: flowID,
		})
	}
	return cl.anns
}

func (cl *compLayout) laneZoneH(g int) float64 {
	n := cl.laneCount(g)
	if n == 0 {
		return 0
	}
	return 2*LanePad + float64(n-1)*LaneStep
}

// materializeY assigns row center lines, gap lane positions and node shapes.
func (cl *compLayout) materializeY() {
	nRows := len(cl.rows)
	cl.rowCY = make([]float64, nRows)
	cl.gapTop = make([]float64, nRows+1)

	// Row height is the tallest shape on the row (>= RowH). Rows made of
	// ordinary events/gateways/tasks are exactly RowH; an expanded
	// sub-process container makes its row taller and pushes lower rows down.
	rowH := make([]float64, nRows)
	for r := 0; r < nRows; r++ {
		h := RowH
		for _, id := range cl.rows[r] {
			if hh := cl.height(id); hh > h {
				h = hh
			}
		}
		rowH[r] = h
	}

	// A lane that a line drops onto straight out of the row above, or
	// rises off straight into the row below, sits at least MinRun from that
	// row, so the line makes a visible run before it turns.
	needAbove, needBelow := cl.laneTouches(rowH)
	y := cl.proseH
	for r := 0; r < nRows; r++ {
		labelAbove := 0.0
		if r > 0 {
			labelAbove = cl.labelH[r-1]
		}
		zone := cl.laneZoneH(r)
		above, below := labelAbove+4, cl.annBandH[r]+4
		if zone > 0 && above+LanePad < needAbove[r] {
			above = needAbove[r] - LanePad
		}
		if zone > 0 && below+LanePad < needBelow[r] {
			below = needBelow[r] - LanePad
		}
		top := y + above + zone + below
		if top-y < MinGapH {
			top = y + MinGapH
		}
		cl.gapTop[r] = top - below - zone
		cl.rowCY[r] = top + rowH[r]/2
		y = top + rowH[r]
	}
	last := 0.0
	if nRows > 0 {
		last = cl.labelH[nRows-1]
	}
	above := last + 4
	if above+LanePad < needAbove[nRows] {
		above = needAbove[nRows] - LanePad
	}
	cl.gapTop[nRows] = y + above

	for _, n := range cl.c.Nodes {
		w, h := cl.sizeOf(n.ID)
		cl.res.Shapes[n.ID] = Rect{
			X: cl.x[n.ID] - w/2,
			Y: cl.rowCY[cl.rowOf[n.ID]] - h/2,
			W: w,
			H: h,
		}
	}
}

// laneTouches returns, per gap, how far its lanes must stay from the edge
// of the row band above (needAbove) and below (needBelow): a lane carrying
// a line that leaves or enters a node of the adjacent row through the face
// towards the gap sits MinRun from that node, whose shape may be inset in
// its row band.
func (cl *compLayout) laneTouches(rowH []float64) (needAbove, needBelow []float64) {
	needAbove = make([]float64, len(cl.rows)+1)
	needBelow = make([]float64, len(cl.rows)+1)
	mark := func(d *docking, node string, gap int) {
		row := cl.rowOf[node]
		if d == nil || gap < 0 || gap > len(cl.rows) {
			return
		}
		need := MinRun - (rowH[row]-cl.height(node))/2
		switch {
		case d.side == sBottom && gap == row+1:
			needAbove[gap] = math.Max(needAbove[gap], need)
		case d.side == sTop && gap == row:
			needBelow[gap] = math.Max(needBelow[gap], need)
		}
	}
	for _, pl := range cl.plans {
		first, firstGap := pl.seg1, pl.g1
		if first == nil {
			first, firstGap = pl.seg2, pl.g2
		}
		lastSeg, lastGap := pl.seg2, pl.g2
		if lastSeg == nil {
			lastSeg, lastGap = pl.seg1, pl.g1
		}
		// A lane of zero length is no turn: the line runs straight through.
		if first != nil && first.hi()-first.lo() > 0.5 {
			mark(pl.exit, pl.src, firstGap)
		}
		if lastSeg != nil && lastSeg.hi()-lastSeg.lo() > 0.5 {
			mark(pl.entry, pl.dst, lastGap)
		}
	}
	return needAbove, needBelow
}

// laneY places lane 0 (the widest segment) at the bottom of the gap,
// furthest from the row above whose under-arcs the gap carries, so wider
// arcs nest outside narrower ones.
func (cl *compLayout) laneY(g, lane int) float64 {
	n := cl.laneCount(g)
	return cl.gapTop[g] + LanePad + float64(n-1-lane)*LaneStep
}

// minShapeX is the leftmost shape edge (for the margin corridor).
func (cl *compLayout) minShapeX() float64 {
	min := math.Inf(1)
	for _, r := range cl.res.Shapes {
		min = math.Min(min, r.X)
	}
	if math.IsInf(min, 1) {
		return 0
	}
	return min
}

// sidePts returns the waypoints where an edge meets a node's top or bottom
// side, ordered away from the shape. A diamond has no flat top or bottom, so
// the edge touches the exact corner and jogs to its own lane over a short
// stub; every other shape is met on its lane directly.
func sidePts(r Rect, side nodeSide, d *docking) []Point {
	y, dir := r.Bottom(), 1.0
	if side == sTop {
		y, dir = r.Y, -1
	}
	if !d.stub {
		return []Point{{r.CX() + d.off, y}}
	}
	return []Point{
		{r.CX(), y},
		{r.CX(), y + dir*StubLen},
		{r.CX() + d.off, y + dir*StubLen},
	}
}

// facePt is where an arriving edge meets a diamond's slanted border at its
// own lane offset. The stub an edge would otherwise jog over ends at the
// exact corner point, which every other edge on that side also uses: two
// arrowheads there land on top of each other and one of them disappears.
// Following the face keeps every arrowhead on its own point of the shape.
func facePt(r Rect, side nodeSide, d *docking) Point {
	dy := math.Abs(d.off) * r.H / r.W
	if side == sTop {
		return Point{r.CX() + d.off, r.Y + dy}
	}
	return Point{r.CX() + d.off, r.Bottom() - dy}
}

// reversed returns pts back to front, turning the points leaving a shape
// into the points arriving at it.
func reversed(pts []Point) []Point {
	out := make([]Point, len(pts))
	for i, p := range pts {
		out[len(pts)-1-i] = p
	}
	return out
}

// materializeEdges turns plans into waypoints.
func (cl *compLayout) materializeEdges() {
	marginBase := cl.minShapeX() - 45
	for _, pl := range cl.plans {
		src, dst := cl.shape(pl.src), cl.shape(pl.dst)
		var pts []Point
		exitX := func() float64 { return src.CX() + pl.exit.off }
		entryX := func() float64 { return dst.CX() + pl.entry.off }
		entryY := func() float64 { return dst.CY() + pl.entry.off }
		leaves := func(side nodeSide) []Point { return sidePts(src, side, pl.exit) }
		arrives := func(side nodeSide) []Point {
			if pl.entry.stub { // only a diamond stubs; arrive on its face
				return []Point{facePt(dst, side, pl.entry)}
			}
			return reversed(sidePts(dst, side, pl.entry))
		}

		switch pl.kind {
		case pkH:
			pts = []Point{{src.Right(), src.CY()}, {dst.X, entryY()}}

		case pkHLeft:
			// Retrograde chain: the row reads right to left.
			pts = []Point{{src.X, src.CY()}, {dst.Right(), dst.CY()}}

		case pkVDown:
			// The two ends share a column unless a docking had to move
			// aside, in which case the run jogs mid-gap.
			mid := (src.Bottom() + dst.Y) / 2
			pts = append(leaves(sBottom), Point{exitX(), mid}, Point{entryX(), mid})
			pts = append(pts, arrives(sTop)...)

		case pkVUp:
			mid := (src.Y + dst.Bottom()) / 2
			pts = append(leaves(sTop), Point{exitX(), mid}, Point{entryX(), mid})
			pts = append(pts, arrives(sBottom)...)

		case pkDownLeftIn:
			pts = append(leaves(sBottom),
				Point{exitX(), entryY()}, Point{dst.X, entryY()})

		case pkUpLeftIn:
			pts = append(leaves(sTop),
				Point{exitX(), entryY()}, Point{dst.X, entryY()})

		case pkUpRightIn:
			// Entry into a right-to-left sky body (rule N3b): rise in the
			// gateway's own column, turn once into the head's right face.
			pts = append(leaves(sTop),
				Point{exitX(), entryY()}, Point{dst.Right(), entryY()})

		case pkDownJog:
			ly := cl.laneY(pl.g1, pl.seg1.lane)
			pts = append(leaves(sBottom),
				Point{exitX(), ly}, Point{pl.corrX, ly},
				Point{pl.corrX, entryY()}, Point{dst.X, entryY()})

		case pkDownTop:
			ly1 := cl.laneY(pl.g1, pl.seg1.lane)
			ly2 := cl.laneY(pl.g2, pl.seg2.lane)
			pts = append(leaves(sBottom),
				Point{exitX(), ly1}, Point{pl.corrX, ly1},
				Point{pl.corrX, ly2}, Point{entryX(), ly2})
			pts = append(pts, arrives(sTop)...)

		case pkRightUp:
			pts = append([]Point{{src.Right(), src.CY()}, {entryX(), src.CY()}},
				arrives(sBottom)...)

		case pkUpBottom:
			ly2 := cl.laneY(pl.g2, pl.seg2.lane)
			pts = leaves(sTop)
			if pl.seg1 != nil {
				ly1 := cl.laneY(pl.g1, pl.seg1.lane)
				pts = append(pts, Point{exitX(), ly1}, Point{pl.corrX, ly1}, Point{pl.corrX, ly2})
			} else {
				pts = append(pts, Point{exitX(), ly2})
			}
			pts = append(pts, Point{entryX(), ly2})
			pts = append(pts, arrives(sBottom)...)

		case pkUnderRow:
			ly := cl.laneY(pl.g1, pl.seg1.lane)
			pts = append(leaves(sBottom), Point{exitX(), ly}, Point{entryX(), ly})
			pts = append(pts, arrives(sBottom)...)

		case pkOverRow:
			// Same shape as pkUnderRow, arching over the row instead.
			ly := cl.laneY(pl.g1, pl.seg1.lane)
			pts = append(leaves(sTop), Point{exitX(), ly}, Point{entryX(), ly})
			pts = append(pts, arrives(sTop)...)

		case pkRootMerge:
			pts = []Point{
				{src.Right(), src.CY()}, {pl.corrX, src.CY()},
				{pl.corrX, entryY()}, {dst.X, entryY()},
			}

		case pkBackBottom:
			ly := cl.laneY(pl.g1, pl.seg1.lane)
			pts = append(leaves(sBottom), Point{exitX(), ly}, Point{entryX(), ly})
			pts = append(pts, arrives(sBottom)...)

		case pkBackTop:
			// A same-row loop whose sky is free arches over the row rather
			// than dipping under it; a LIFTED loop-return source (rule N3)
			// drops out of its bottom into the same sky lane instead. The
			// exit docking carries the side either way.
			ly := cl.laneY(pl.g1, pl.seg1.lane)
			pts = append(leaves(pl.exit.side), Point{exitX(), ly}, Point{entryX(), ly})
			pts = append(pts, arrives(sTop)...)

		case pkLeftDown:
			// Rule N3b return: out of the body's left face, back along its
			// own row, one turn down into the target's top.
			y := src.CY() + pl.exit.off
			pts = []Point{{src.X, y}, {entryX(), y}}
			pts = append(pts, arrives(sTop)...)

		case pkBackMargin:
			mx := marginBase - float64(pl.marginIdx)*15
			ly1 := cl.laneY(pl.g1, pl.seg1.lane)
			ly2 := cl.laneY(pl.g2, pl.seg2.lane)
			exitSide, entrySide := sBottom, sBottom
			if !pl.backEntry {
				entrySide = sTop
				if cl.rowOf[pl.src] < cl.rowOf[pl.dst] {
					exitSide = sTop
				}
			}
			pts = append(leaves(exitSide),
				Point{exitX(), ly1}, Point{mx, ly1},
				Point{mx, ly2}, Point{entryX(), ly2})
			pts = append(pts, arrives(entrySide)...)
		}
		cl.res.Edges[pl.id] = cleanPath(pts)
	}
}

// cleanPath removes zero-length segments and collinear midpoints.
func cleanPath(pts []Point) []Point {
	if len(pts) < 2 {
		return pts
	}
	out := []Point{pts[0]}
	for _, p := range pts[1:] {
		last := out[len(out)-1]
		if math.Abs(p.X-last.X) < 0.5 && math.Abs(p.Y-last.Y) < 0.5 {
			continue
		}
		out = append(out, p)
	}
	// Merge collinear runs.
	merged := []Point{out[0]}
	for i := 1; i < len(out); i++ {
		if i+1 < len(out) {
			a, b, c := merged[len(merged)-1], out[i], out[i+1]
			if (sameX(a, b) && sameX(b, c)) || (sameY(a, b) && sameY(b, c)) {
				continue
			}
		}
		merged = append(merged, out[i])
	}
	return merged
}

func sameX(a, b Point) bool { return math.Abs(a.X-b.X) < 0.5 }
func sameY(a, b Point) bool { return math.Abs(a.Y-b.Y) < 0.5 }
