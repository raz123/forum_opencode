package debate

import "math"

// WeightedScore applies a rubric to one position's 0..10 criterion scores and
// normalizes the result to 0..100, rounded to two decimals. The formula is
// deterministic: sum(weight_i * score_i) * 10.
func WeightedScore(s CriteriaScores, w Weights) float64 {
	raw := s.Evidence*w.Evidence +
		s.Logic*w.Logic +
		s.Rebuttal*w.Rebuttal +
		s.IntellectualHonesty*w.IntellectualHonesty
	return round2(raw * 10)
}

// AverageScores computes the mean weighted score for each position across the
// independent ballots. The result is deterministic and rounded to two
// decimals.
func AverageScores(ballots map[string]Ballot, w Weights) map[string]float64 {
	out := make(map[string]float64, len(ValidSides))
	if len(ballots) == 0 {
		return out
	}
	for _, target := range ValidSides {
		total := 0.0
		n := 0
		for _, evaluator := range ValidSides {
			b, ok := ballots[evaluator]
			if !ok {
				continue
			}
			sc, ok := b.Scores[target]
			if !ok {
				continue
			}
			total += WeightedScore(sc, w)
			n++
		}
		if n > 0 {
			out[target] = round2(total / float64(n))
		}
	}
	return out
}

// round2 rounds to two decimal places deterministically.
func round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return v
	}
	return math.Round(v*100) / 100
}
