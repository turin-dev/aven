package avenql

import "math"

// Hist는 OpenTelemetry 방식의 지수 히스토그램이다. 양수와 음수마다 버킷을 최대 maxBuckets개 두고,
// 값이 그보다 넓게 퍼지면 scale을 낮춰 이웃 버킷을 합친다. count, sum, min, max는 정확하고
// 백분위수는 버킷 안에서 로그 눈금으로 보간한 추정값이다.
type Hist struct {
	Scale    int
	Pos, Neg buckets
	Zero     uint64
	Count    uint64
	Sum      float64
	Min, Max float64
}

type buckets struct {
	Offset int
	Counts []uint64
}

const (
	maxBuckets   = 160
	initialScale = 4
)

func newHist() *Hist { return &Hist{Scale: initialScale, Min: math.Inf(1), Max: math.Inf(-1)} }

// bucketIndex는 v(> 0)가 들어갈 버킷이다. 버킷 i는 (base^i, base^(i+1)]이고 base = 2^(2^-scale)이다.
func bucketIndex(v float64, scale int) int {
	return int(math.Ceil(math.Log2(v)*math.Ldexp(1, scale))) - 1
}

func bucketLower(i, scale int) float64 { return math.Exp2(float64(i) * math.Ldexp(1, -scale)) }

// Add는 값 하나를 넣는다.
func (h *Hist) Add(v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	h.Count++
	h.Sum += v
	h.Min, h.Max = math.Min(h.Min, v), math.Max(h.Max, v)
	switch {
	case v > 0:
		h.addBucket(&h.Pos, v, 1)
	case v < 0:
		h.addBucket(&h.Neg, -v, 1)
	default:
		h.Zero++
	}
}

func (h *Hist) addBucket(b *buckets, v float64, n uint64) {
	i := bucketIndex(v, h.Scale)
	for !b.fits(i) {
		h.downscale()
		i = bucketIndex(v, h.Scale)
	}
	b.add(i, n)
}

func (b *buckets) fits(i int) bool {
	if len(b.Counts) == 0 {
		return true
	}
	lo, hi := min(b.Offset, i), max(b.Offset+len(b.Counts)-1, i)
	return hi-lo+1 <= maxBuckets
}

func (b *buckets) add(i int, n uint64) {
	if len(b.Counts) == 0 {
		b.Offset, b.Counts = i, []uint64{n}
		return
	}
	if i < b.Offset {
		grown := make([]uint64, b.Offset-i+len(b.Counts))
		copy(grown[b.Offset-i:], b.Counts)
		b.Offset, b.Counts = i, grown
	}
	if end := b.Offset + len(b.Counts); i >= end {
		b.Counts = append(b.Counts, make([]uint64, i-end+1)...)
	}
	b.Counts[i-b.Offset] += n
}

// downscale은 scale을 하나 낮춰 버킷 둘씩을 합친다.
func (h *Hist) downscale() {
	h.Scale--
	for _, b := range []*buckets{&h.Pos, &h.Neg} {
		old := *b
		*b = buckets{}
		for j, n := range old.Counts {
			if n > 0 {
				b.add((old.Offset+j)>>1, n)
			}
		}
	}
}

// Merge는 o의 분포를 h에 더한다. 두 분포 값이 모두 들어가는 scale이 된다.
func (h *Hist) Merge(o *Hist) {
	if o == nil || o.Count == 0 {
		return
	}
	src := o.clone()
	for {
		target := min(h.Scale, src.Scale)
		for h.Scale > target {
			h.downscale()
		}
		for src.Scale > target {
			src.downscale()
		}
		if h.Pos.fitsAll(src.Pos) && h.Neg.fitsAll(src.Neg) {
			break
		}
		h.downscale()
	}
	for j, n := range src.Pos.Counts {
		h.Pos.add(src.Pos.Offset+j, n)
	}
	for j, n := range src.Neg.Counts {
		h.Neg.add(src.Neg.Offset+j, n)
	}
	h.Zero += src.Zero
	h.Count += src.Count
	h.Sum += src.Sum
	h.Min, h.Max = math.Min(h.Min, src.Min), math.Max(h.Max, src.Max)
}

// fitsAll은 o의 버킷 범위를 더해도 maxBuckets 안인지다.
func (b *buckets) fitsAll(o buckets) bool {
	return len(o.Counts) == 0 || (b.fits(o.Offset) && b.fits(o.Offset+len(o.Counts)-1) &&
		(len(b.Counts) == 0 || max(b.Offset+len(b.Counts), o.Offset+len(o.Counts))-min(b.Offset, o.Offset) <= maxBuckets))
}

func (h *Hist) clone() *Hist {
	c := *h
	c.Pos.Counts = append([]uint64(nil), h.Pos.Counts...)
	c.Neg.Counts = append([]uint64(nil), h.Neg.Counts...)
	return &c
}

// Mean은 평균이다. 비었으면 NaN.
func (h *Hist) Mean() float64 {
	if h == nil || h.Count == 0 {
		return math.NaN()
	}
	return h.Sum / float64(h.Count)
}

// Quantile은 q(0~1) 백분위수의 추정값이다. 비었으면 NaN.
// q가 든 버킷을 찾아 그 안에서 로그 눈금으로 보간하고, 결과는 [Min, Max] 안으로 자른다.
func (h *Hist) Quantile(q float64) float64 {
	if h == nil || h.Count == 0 {
		return math.NaN()
	}
	if q <= 0 {
		return h.Min
	}
	if q >= 1 {
		return h.Max
	}
	rank := q * float64(h.Count)
	clamp := func(v float64) float64 { return math.Max(h.Min, math.Min(h.Max, v)) }
	seen := 0.0
	// 음수: 절댓값이 큰 버킷(가장 작은 값)부터.
	for j := len(h.Neg.Counts) - 1; j >= 0; j-- {
		n := float64(h.Neg.Counts[j])
		if n > 0 && seen+n >= rank {
			i := h.Neg.Offset + j
			lo, hi := bucketLower(i, h.Scale), bucketLower(i+1, h.Scale)
			frac := (rank - seen) / n
			return clamp(-hi * math.Pow(lo/hi, frac))
		}
		seen += n
	}
	if seen+float64(h.Zero) >= rank {
		return clamp(0)
	}
	seen += float64(h.Zero)
	for j, c := range h.Pos.Counts {
		n := float64(c)
		if n > 0 && seen+n >= rank {
			i := h.Pos.Offset + j
			lo, hi := bucketLower(i, h.Scale), bucketLower(i+1, h.Scale)
			frac := (rank - seen) / n
			return clamp(lo * math.Pow(hi/lo, frac))
		}
		seen += n
	}
	return h.Max
}
