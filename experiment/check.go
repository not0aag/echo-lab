package experiment

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// Tolerance is how far a recomputed level may drift from the saved one
// and still count as the same result. Runs on one machine agree exactly;
// across CPUs, fused multiply-add and libm differences move the last few
// bits, which is many orders of magnitude below this.
const Tolerance = 1e-6 // dB

// Report says whether a saved result was reproduced.
type Report struct {
	Then, Now Engine
	// Problems is empty when everything matched.
	Problems []string
	// WorstDB is the largest level difference found.
	WorstDB float64
}

// OK reports whether the experiment reproduced.
func (r *Report) OK() bool { return len(r.Problems) == 0 }

// Check runs a saved experiment again and compares the new results with
// the ones in the file.
func Check(ctx context.Context, e *Experiment) (*Report, error) {
	if e.Results == nil {
		return nil, errors.New("the experiment has no saved results to check; run it first")
	}
	saved := e.Results
	out, err := Simulate(ctx, e, nil)
	if err != nil {
		return nil, err
	}
	now := Summarize(out)
	r := &Report{Then: saved.Engine, Now: now.Engine}
	bad := func(format string, a ...any) { r.Problems = append(r.Problems, fmt.Sprintf(format, a...)) }
	if len(saved.Variants) != len(now.Variants) {
		bad("saved results have %d variants, the experiment has %d", len(saved.Variants), len(now.Variants))
		return r, nil
	}
	db := func(where string, a, b float64) {
		d := math.Abs(a - b)
		if math.IsNaN(d) {
			d = math.Inf(1)
		}
		r.WorstDB = max(r.WorstDB, d)
		if d > Tolerance {
			bad("%s: saved %.6f dB, now %.6f dB", where, a, b)
		}
	}
	optDB := func(where string, a, b *float64) {
		switch {
		case a == nil && b == nil:
		case a == nil || b == nil:
			bad("%s: saved %s, now %s", where, show(a), show(b))
		default:
			db(where, *a, *b)
		}
	}
	for i, sv := range saved.Variants {
		nv := now.Variants[i]
		if sv.Name != nv.Name {
			bad("variant %d is %q in the results and %q in the experiment", i+1, sv.Name, nv.Name)
			continue
		}
		if sv.SceneSHA256 != nv.SceneSHA256 {
			bad("%s: the scene is not the one the results came from", sv.Name)
		}
		if len(sv.Listeners) != len(nv.Listeners) {
			bad("%s: %d listeners saved, %d now", sv.Name, len(sv.Listeners), len(nv.Listeners))
			continue
		}
		for j, sl := range sv.Listeners {
			nl := nv.Listeners[j]
			at := sv.Name + ", " + sl.ID
			if sl.ID != nl.ID || sl.Paths != nl.Paths || sl.Reflected != nl.Reflected || sl.Diffracted != nl.Diffracted {
				bad("%s: saved %d paths (%d reflected, %d bent), now %d (%d, %d)", at,
					sl.Paths, sl.Reflected, sl.Diffracted, nl.Paths, nl.Reflected, nl.Diffracted)
				continue
			}
			for b := range min(len(sl.LevelDB), len(nl.LevelDB)) {
				db(fmt.Sprintf("%s, band %d", at, b+1), sl.LevelDB[b], nl.LevelDB[b])
			}
			optDB(at+", overall", sl.OverallDB, nl.OverallDB)
			if sl.FirstMS != nil && nl.FirstMS != nil && math.Abs(*sl.FirstMS-*nl.FirstMS) > 1e-6 {
				bad("%s: first arrival saved at %.6f ms, now %.6f ms", at, *sl.FirstMS, *nl.FirstMS)
			}
		}
		switch sg, ng := sv.Grid, nv.Grid; {
		case sg == nil && ng == nil:
		case sg == nil || ng == nil:
			bad("%s: grid saved %v, grid now %v", sv.Name, sg != nil, ng != nil)
		default:
			if sg.Cells != ng.Cells || sg.Reached != ng.Reached || sg.Direct != ng.Direct {
				bad("%s: grid saved %d cells (%d reached, %d direct), now %d (%d, %d)", sv.Name,
					sg.Cells, sg.Reached, sg.Direct, ng.Cells, ng.Reached, ng.Direct)
			}
			optDB(sv.Name+", grid median", sg.MedianDB, ng.MedianDB)
		}
	}
	return r, nil
}

func show(p *float64) string {
	if p == nil {
		return "nothing"
	}
	return fmt.Sprintf("%.6f", *p)
}
