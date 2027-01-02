package eval

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/causewayai/hivemind/internal/embedding"
)

// Report is what one provider scored on Pairs.
type Report struct {
	Dim   int
	Ranks []int // 1-based rank of each pair's memory for its query; 0 if absent
	Top1  int
	Top3  int
	MRR   float64
	// L2 distances, the measure sqlite-vec's vec0 uses.
	Related    Spread // a query to its own memory
	Unrelated  Spread // a query to every other memory
	NoAnswer   Spread // an unanswerable query to its nearest memory
	Cutoffs    []Cutoff
	MemoryTime time.Duration // median embed time per memory
	QueryTime  time.Duration // median embed time per query
}

// Cutoff is what discarding results further than Distance would do.
type Cutoff struct {
	Distance  float64
	Found     int     // pairs whose own memory is kept
	NoAnswer  int     // unanswerable queries that still get a result
	Unrelated float64 // other memories kept per query, on average
}

// Spread summarises a set of distances.
type Spread struct{ Min, P10, Median, Mean, P90, Max float64 }

// Score fills Top1, Top3 and MRR from Ranks.
func (r *Report) Score() {
	r.Top1, r.Top3, r.MRR = 0, 0, 0
	for _, rank := range r.Ranks {
		if rank == 0 {
			continue
		}
		if rank == 1 {
			r.Top1++
		}
		if rank <= 3 {
			r.Top3++
		}
		r.MRR += 1 / float64(rank)
	}
	r.MRR /= float64(len(r.Ranks))
}

// Evaluate embeds every memory and query with docs and queries, which differ
// only for models that prefix queries.
func Evaluate(ctx context.Context, docs, queries embedding.Provider) (Report, error) {
	var r Report
	embed := func(p embedding.Provider, text string, times *[]time.Duration) ([]float32, error) {
		start := time.Now()
		v, err := p.Embed(ctx, text)
		if times != nil {
			*times = append(*times, time.Since(start))
		}
		if err != nil {
			return nil, fmt.Errorf("embed %q: %w", text, err)
		}
		return v, nil
	}

	var memTimes, queryTimes []time.Duration
	memories := make([][]float32, len(Pairs))
	for i, pair := range Pairs {
		v, err := embed(docs, pair.Memory, &memTimes)
		if err != nil {
			return r, err
		}
		memories[i] = v
	}
	r.Dim = len(memories[0])

	var related, unrelated, noAnswer []float64
	for i, pair := range Pairs {
		q, err := embed(queries, pair.Query, &queryTimes)
		if err != nil {
			return r, err
		}
		own := distance(q, memories[i])
		rank := 1
		for j, m := range memories {
			if j == i {
				continue
			}
			d := distance(q, m)
			unrelated = append(unrelated, d)
			if d < own {
				rank++
			}
		}
		related = append(related, own)
		r.Ranks = append(r.Ranks, rank)
	}
	for _, query := range Unanswerable {
		q, err := embed(queries, query, nil)
		if err != nil {
			return r, err
		}
		nearest := math.Inf(1)
		for _, m := range memories {
			nearest = math.Min(nearest, distance(q, m))
		}
		noAnswer = append(noAnswer, nearest)
	}

	for _, c := range []float64{0.9, 1.0, 1.1, 1.2, 1.25, 1.3, 1.35} {
		r.Cutoffs = append(r.Cutoffs, Cutoff{
			Distance:  c,
			Found:     within(related, c),
			NoAnswer:  within(noAnswer, c),
			Unrelated: float64(within(unrelated, c)) / float64(len(Pairs)),
		})
	}

	r.Score()
	r.Related, r.Unrelated, r.NoAnswer = spread(related), spread(unrelated), spread(noAnswer)
	r.MemoryTime, r.QueryTime = median(memTimes), median(queryTimes)
	return r, nil
}

func distance(a, b []float32) float64 {
	var sum float64
	for i := range a {
		d := float64(a[i] - b[i])
		sum += d * d
	}
	return math.Sqrt(sum)
}

func within(v []float64, limit float64) int {
	n := 0
	for _, x := range v {
		if x <= limit {
			n++
		}
	}
	return n
}

func spread(v []float64) Spread {
	slices.Sort(v)
	var sum float64
	for _, x := range v {
		sum += x
	}
	at := func(q float64) float64 { return v[int(math.Round(q*float64(len(v)-1)))] }
	return Spread{Min: v[0], P10: at(0.1), Median: at(0.5), Mean: sum / float64(len(v)), P90: at(0.9), Max: v[len(v)-1]}
}

func median(v []time.Duration) time.Duration {
	slices.Sort(v)
	return v[len(v)/2]
}
