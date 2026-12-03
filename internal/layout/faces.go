package layout

import "math"

// faceClear is how far a moved run must stay from a shape it does not
// connect.
const faceClear = 10.0

// arrivalSide is the face of its target a route enters, read off its final
// run: a rise enters the bottom, a drop the top, a run to the right the left
// side and a run to the left the right side.
func arrivalSide(pts []Point) nodeSide {
	a, b := pts[len(pts)-2], pts[len(pts)-1]
	if sameX(a, b) {
		if b.Y < a.Y {
			return sBottom
		}
		return sTop
	}
	if b.X > a.X {
		return sLeft
	}
	return sRight
}

// departureSide is the face of its source a route leaves, read off its
// first run.
func departureSide(pts []Point) nodeSide {
	a, b := pts[0], pts[1]
	if sameX(a, b) {
		if b.Y > a.Y {
			return sBottom
		}
		return sTop
	}
	if b.X > a.X {
		return sRight
	}
	return sLeft
}

// alignFaces makes every line meet its node at the centre of the side it
// uses (rule 7): a diamond's vertex, a circle's top, bottom, left or right
// point, a rectangle's side midpoint. Lines entering one side end in ONE
// arrowhead on one shared final run (rule 9), the longest member owning it;
// lines leaving one side leave on one trunk and peel off where each turns.
//
// A line whose own column cannot reach the centre — a shape stands in the
// centre column further out — keeps its column and turns into the centre
// column close to the face, in the gap next to it.
//
// A side that carries both incoming and outgoing lines cannot give both the
// centre: the outgoing trunk keeps it and the arrivals share one point
// beside it.
//
// It runs on the finished routes because only they show where each line
// really comes from and goes to.
func (cl *compLayout) alignFaces() {
	in := map[sideKey][]*edgePlan{}
	out := map[sideKey][]*edgePlan{}
	seen := map[sideKey]bool{}
	var order []sideKey
	add := func(k sideKey) {
		if !seen[k] {
			seen[k] = true
			order = append(order, k)
		}
	}
	cl.faceIn, cl.faceOut = map[string]sideKey{}, map[string]sideKey{}
	for _, pl := range cl.plans {
		pts := cl.res.Edges[pl.id]
		if len(pts) < 2 {
			continue
		}
		ko := sideKey{pl.src, departureSide(pts)}
		ki := sideKey{pl.dst, arrivalSide(pts)}
		cl.faceOut[pl.id], cl.faceIn[pl.id] = ko, ki
		add(ko)
		out[ko] = append(out[ko], pl)
		add(ki)
		in[ki] = append(in[ki], pl)
	}
	for _, k := range order {
		both := len(in[k]) > 0 && len(out[k]) > 0
		if len(out[k]) > 0 {
			cl.alignGroup(k, out[k], true)
		}
		switch {
		case both:
			cl.mergeBeside(k, in[k])
		case len(in[k]) > 0:
			cl.alignGroup(k, in[k], false)
		}
	}
}

// faceGeom describes one side of a node: whether lines meet it vertically,
// its centre along the side and how far along it a line may meet it.
type faceGeom struct {
	k        sideKey
	r        Rect
	vertical bool
	center   float64
	maxOff   float64
	gateway  bool
}

func (cl *compLayout) faceGeom(k sideKey) faceGeom {
	f := faceGeom{k: k, r: cl.shape(k.node), vertical: k.side == sTop || k.side == sBottom}
	f.gateway = cl.node(k.node).Kind.IsGateway()
	f.center, f.maxOff = f.r.CX(), f.r.W/2-4
	if !f.vertical {
		f.center, f.maxOff = f.r.CY(), f.r.H/2-4
		if !cl.isActivity(k.node) {
			f.maxOff = 0 // a circle or diamond has one point on its side
		}
	}
	return f
}

// at is the point where a line meeting the side at slot c touches the
// shape; a diamond is met on its slanted face.
func (f faceGeom) at(c float64) Point {
	dy := 0.0
	if f.gateway {
		dy = math.Abs(c-f.r.CX()) * f.r.H / f.r.W
	}
	switch f.k.side {
	case sBottom:
		return Point{c, f.r.Bottom() - dy}
	case sTop:
		return Point{c, f.r.Y + dy}
	case sLeft:
		return Point{f.r.X, c}
	}
	return Point{f.r.Right(), c}
}

// along is a point's coordinate along the side.
func (f faceGeom) along(p Point) float64 {
	if f.vertical {
		return p.X
	}
	return p.Y
}

// across is a point's coordinate perpendicular to the side.
func (f faceGeom) across(p Point) float64 {
	if f.vertical {
		return p.Y
	}
	return p.X
}

// point builds a point from its along and across coordinates.
func (f faceGeom) point(along, across float64) Point {
	if f.vertical {
		return Point{along, across}
	}
	return Point{across, along}
}

// alignGroup moves every member of one side's incoming (out=false) or
// outgoing (out=true) group onto the side's centre. Each member is worked
// on face-end last: an outgoing route is reversed, and a diamond stub at
// its start is dropped first so it leaves on the trunk itself.
func (cl *compLayout) alignGroup(k sideKey, ms []*edgePlan, out bool) {
	f := cl.faceGeom(k)
	attach := f.at(f.center)
	member := map[string]bool{}
	for _, pl := range ms {
		member[pl.id] = true
	}
	for _, pl := range ms {
		cur := cl.res.Edges[pl.id]
		base, stubbed := cur, false
		if out {
			var s []Point
			s, stubbed = stripStub(cur, f.vertical)
			base = reversed(s)
		}
		if !stubbed && samePoint(base[len(base)-1], attach) {
			continue
		}
		// Other arrivals' join points: turning in at one of them puts this
		// member's jog on the same line instead of beside it.
		var joins []float64
		for _, o := range ms {
			if o == pl || out {
				continue
			}
			p := cl.res.Edges[o.id]
			if out {
				p = reversed(p)
			}
			joins = append(joins, math.Abs(f.across(p[len(p)-2])-f.across(attach)))
		}
		best := cl.bestOption(f, pl, base, attach, member, joins, out)
		if best == nil {
			continue // stays where it is; the all-fixtures test reports it
		}
		if out {
			best = reversed(best)
		}
		cl.res.Edges[pl.id] = best
	}
	if out {
		return
	}
	cl.declareMerge(ms, attach)
}

// bestOption picks how one member reaches the face: stretch the run before
// its final run so the final run stands in the centre column, or keep its
// column and turn into the centre column at depth d from the face. Invalid
// options brush a shape, double back or lie on an unrelated line; among the
// rest the fewest crossings win, then the stretch, then a turn on another
// arrival's line, then a turn halfway to the nearest obstacle.
func (cl *compLayout) bestOption(f faceGeom, pl *edgePlan, base []Point, attach Point,
	member map[string]bool, joins []float64, out bool) []Point {
	n := len(base)
	prev := base[n-2]
	c := f.along(attach)
	face := f.across(attach)
	dir := 1.0
	if f.across(prev) < face {
		dir = -1
	}
	reach := math.Abs(f.across(prev) - face)

	// The nearest shape between the face and the member's own approach,
	// across the band from its column to the centre column.
	limit := reach
	lo, hi := math.Min(c, f.along(prev))-faceClear, math.Max(c, f.along(prev))+faceClear
	for id, r := range cl.res.Shapes {
		if id == f.k.node {
			continue
		}
		rl, rh := r.X, r.Right()
		nl, nh := r.Y, r.Bottom()
		if !f.vertical {
			rl, rh, nl, nh = r.Y, r.Bottom(), r.X, r.Right()
		}
		if rh < lo || rl > hi {
			continue
		}
		var d float64
		if dir > 0 {
			d = nl - face
		} else {
			d = face - nh
		}
		if d > 0 && d < limit {
			limit = d
		}
	}

	type option struct {
		pts            []Point
		cross          int
		onJoin, dogleg bool
		dist           float64
	}
	var best *option
	try := func(raw []Point, dogleg bool, d float64) {
		if hasSpike(raw) {
			return
		}
		nw := cleanPath(raw)
		old, cand := cl.res.Edges[pl.id], nw
		if out {
			cand = reversed(nw)
		}
		o := option{pts: nw, dogleg: dogleg, dist: math.Abs(d - limit/2)}
		for _, j := range joins {
			if dogleg && math.Abs(j-d) < 0.5 {
				o.onJoin = true
			}
		}
		for _, s := range movedSegs(old, cand) {
			if !cl.segClear(pl, s, cand) {
				return
			}
			for id, pts := range cl.res.Edges {
				if id == pl.id || member[id] || cl.related(pl.id, id) {
					continue
				}
				for j := 0; j+1 < len(pts); j++ {
					if overlapLen(s[0], s[1], pts[j], pts[j+1]) > 0.5 {
						return
					}
				}
			}
		}
		// Crossings are counted over the whole route, so options that move
		// different runs compare fairly.
		for i := 0; i+1 < len(cand); i++ {
			for id, pts := range cl.res.Edges {
				if id == pl.id {
					continue
				}
				for j := 0; j+1 < len(pts); j++ {
					if properCrossing(cand[i], cand[i+1], pts[j], pts[j+1]) {
						o.cross++
					}
				}
			}
		}
		better := best == nil || o.cross < best.cross
		if !better && o.cross == best.cross {
			switch {
			case o.dogleg != best.dogleg:
				better = !o.dogleg
			case o.onJoin != best.onJoin:
				better = o.onJoin
			default:
				better = o.dist < best.dist
			}
		}
		if better {
			best = &o
		}
	}

	try(retarget(base, f.vertical, c, attach), false, 0)
	if math.Abs(f.along(prev)-c) > 0.5 {
		depths := append([]float64{}, joins...)
		for d := MinRun; d <= limit-MinRun; d += 2 {
			depths = append(depths, d)
		}
		for _, d := range depths {
			if d < MinRun-0.5 || d >= reach-0.5 || d > limit-0.5 {
				continue
			}
			jy := face + dir*d
			raw := append([]Point{}, base[:n-1]...)
			raw = append(raw, f.point(f.along(prev), jy), f.point(c, jy), attach)
			try(raw, true, d)
		}
	}
	if best == nil {
		return nil
	}
	return best.pts
}

// mergeBeside gives the arrivals of a side that also carries outgoing lines
// one shared point beside the centre, which the outgoing trunk keeps.
func (cl *compLayout) mergeBeside(k sideKey, ms []*edgePlan) {
	f := cl.faceGeom(k)
	last := func(pl *edgePlan) Point { p := cl.res.Edges[pl.id]; return p[len(p)-1] }
	one := true
	for _, pl := range ms[1:] {
		if !samePoint(last(pl), last(ms[0])) {
			one = false
		}
	}
	if one {
		cl.declareMerge(ms, last(ms[0]))
		return
	}
	member := map[string]bool{}
	for _, pl := range ms {
		member[pl.id] = true
	}
	for i := 1; float64(i)*SlotStep <= f.maxOff; i++ {
		for _, s := range []float64{-1, 1} {
			c := f.center + s*float64(i)*SlotStep
			attach := f.at(c)
			paths := map[string][]Point{}
			ok := true
			for _, pl := range ms {
				p := cl.bestOption(f, pl, cl.res.Edges[pl.id], attach, member, nil, false)
				if p == nil {
					ok = false
					break
				}
				paths[pl.id] = p
			}
			if !ok {
				continue
			}
			for id, p := range paths {
				cl.res.Edges[id] = p
			}
			cl.declareMerge(ms, attach)
			return
		}
	}
}

// declareMerge declares the members ending on attach one arrow: the one
// with the longest final run owns it and every other one's run lies inside.
func (cl *compLayout) declareMerge(ms []*edgePlan, attach Point) {
	finalLen := func(pts []Point) float64 {
		a, b := pts[len(pts)-2], pts[len(pts)-1]
		return math.Abs(a.X-b.X) + math.Abs(a.Y-b.Y)
	}
	var on []*edgePlan
	for _, pl := range ms {
		delete(cl.res.Merged, pl.id)
		p := cl.res.Edges[pl.id]
		if samePoint(p[len(p)-1], attach) {
			on = append(on, pl)
		}
	}
	if len(on) < 2 {
		return
	}
	owner := on[0]
	for _, pl := range on[1:] {
		fi, fo := finalLen(cl.res.Edges[pl.id]), finalLen(cl.res.Edges[owner.id])
		if fi > fo+0.5 || (math.Abs(fi-fo) <= 0.5 && pl.id < owner.id) {
			owner = pl
		}
	}
	for _, pl := range on {
		if pl != owner {
			cl.res.Merged[pl.id] = owner.id
		}
	}
}

// stripStub drops the short stub a diamond exit jogs over before its own
// run (see sidePts), so the run can start on the trunk itself. The result
// may start with one oblique segment; retarget straightens it.
func stripStub(pts []Point, vertical bool) ([]Point, bool) {
	if len(pts) < 4 {
		return pts, false
	}
	p0, p1, p2, p3 := pts[0], pts[1], pts[2], pts[3]
	perp := func(a, b Point) bool {
		if vertical {
			return sameX(a, b) && !sameY(a, b)
		}
		return sameY(a, b) && !sameX(a, b)
	}
	par := func(a, b Point) bool {
		if vertical {
			return sameY(a, b) && !sameX(a, b)
		}
		return sameX(a, b) && !sameY(a, b)
	}
	length := math.Abs(p1.X-p0.X) + math.Abs(p1.Y-p0.Y)
	same := (p1.X-p0.X)*(p3.X-p2.X)+(p1.Y-p0.Y)*(p3.Y-p2.Y) > 0
	if !perp(p0, p1) || length > StubLen+0.5 || !par(p1, p2) || !perp(p2, p3) || !same {
		return pts, false
	}
	return append([]Point{p0}, pts[3:]...), true
}

// retarget points a route's final run at slot c of its face, ending on end.
// The run before it is perpendicular, so it simply stretches or shrinks to
// the new slot; a route that is one straight run gets a jog halfway.
func retarget(pts []Point, vertical bool, c float64, end Point) []Point {
	n := len(pts)
	if n >= 3 {
		prev := pts[n-2]
		if vertical {
			prev.X = c
		} else {
			prev.Y = c
		}
		out := append([]Point{}, pts[:n-2]...)
		return append(out, prev, end)
	}
	a := pts[0]
	if vertical {
		mid := (a.Y + end.Y) / 2
		return []Point{a, {a.X, mid}, {c, mid}, end}
	}
	mid := (a.X + end.X) / 2
	return []Point{a, {mid, a.Y}, {mid, c}, end}
}

// hasSpike reports a route that doubles back on itself along one line, or
// one that is not axis-parallel.
func hasSpike(pts []Point) bool {
	var segs [][2]Point
	for i := 0; i+1 < len(pts); i++ {
		if samePoint(pts[i], pts[i+1]) {
			continue
		}
		if !sameX(pts[i], pts[i+1]) && !sameY(pts[i], pts[i+1]) {
			return true
		}
		segs = append(segs, [2]Point{pts[i], pts[i+1]})
	}
	for i := 0; i+1 < len(segs); i++ {
		a, b := segs[i], segs[i+1]
		if !collinearSeg(a[0], a[1], b[0], b[1]) {
			continue
		}
		if (a[1].X-a[0].X)*(b[1].X-b[0].X) < 0 || (a[1].Y-a[0].Y)*(b[1].Y-b[0].Y) < 0 {
			return true
		}
	}
	return false
}

// movedSegs lists the segments of nw that old does not have.
func movedSegs(old, nw []Point) [][2]Point {
	var out [][2]Point
	for i := 0; i+1 < len(nw); i++ {
		found := false
		for j := 0; j+1 < len(old); j++ {
			if samePoint(nw[i], old[j]) && samePoint(nw[i+1], old[j+1]) {
				found = true
				break
			}
		}
		if !found {
			out = append(out, [2]Point{nw[i], nw[i+1]})
		}
	}
	return out
}

// segClear reports whether a moved run of pl keeps out of every shape: out
// of its own source and, before the final run, its target, and faceClear
// away from every other one.
func (cl *compLayout) segClear(pl *edgePlan, s [2]Point, pts []Point) bool {
	final := samePoint(s[1], pts[len(pts)-1])
	for id, r := range cl.res.Shapes {
		switch id {
		case pl.src:
			if segIntersectsRect(s[0], s[1], r.Grow(-2)) {
				return false
			}
		case pl.dst:
			if !final && segIntersectsRect(s[0], s[1], r.Grow(-2)) {
				return false
			}
		default:
			if segIntersectsRect(s[0], s[1], r.Grow(faceClear)) {
				return false
			}
		}
	}
	return true
}

// overlapLen is the length two collinear axis-parallel segments share.
func overlapLen(a1, a2, b1, b2 Point) float64 {
	if !collinearSeg(a1, a2, b1, b2) {
		return 0
	}
	if sameX(a1, a2) {
		return math.Min(math.Max(a1.Y, a2.Y), math.Max(b1.Y, b2.Y)) -
			math.Max(math.Min(a1.Y, a2.Y), math.Min(b1.Y, b2.Y))
	}
	return math.Min(math.Max(a1.X, a2.X), math.Max(b1.X, b2.X)) -
		math.Max(math.Min(a1.X, a2.X), math.Min(b1.X, b2.X))
}

// related reports whether two flows may share a line: they end on the same
// side of one node (one bundle) or leave the same side of one node (one
// trunk).
func (cl *compLayout) related(a, b string) bool {
	ia, oka := cl.faceIn[a]
	ib, okb := cl.faceIn[b]
	if oka && okb && ia == ib {
		return true
	}
	oa, oka := cl.faceOut[a]
	ob, okb := cl.faceOut[b]
	return oka && okb && oa == ob
}
