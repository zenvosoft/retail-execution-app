package domain

// Part is one of the four parts of a score, in percent.
type Part struct {
	Used  bool    `json:"used"` // false = there was nothing to judge
	Value float64 `json:"value"`
}

// Score is the result of a visit.
type Score struct {
	Shelf   Part    `json:"shelf"`
	Price   Part    `json:"price"`
	Space   Part    `json:"space"`
	Display Part    `json:"display"`
	Total   float64 `json:"total"`
}

func part(sum float64, n int) Part {
	if n == 0 {
		return Part{}
	}
	return Part{Used: true, Value: sum / float64(n) * 100}
}

// score works out the four parts and the total:
//
//	shelf   = must-have products on the shelf / must-have products
//	price   = products with a price in the range / products on the shelf that have a range
//	space   = average over the categories of (our share / agreed share), at most 1
//	display = average of the promised displays: good 1, partly 0.5, missing 0
//	total   = sum(weight x part) / sum(weight) over the parts that were judged
func score(x Settings, checks []Check, spaces []Space, shown []DisplayCheck) Score {
	var s Score
	have, must, right, ranged := 0.0, 0, 0.0, 0
	for _, c := range checks {
		if c.Must {
			must++
			if c.State == OnShelf {
				have++
			}
		}
		if c.State == OnShelf && c.Ranged() {
			ranged++
			if c.PriceOK() {
				right++
			}
		}
	}
	s.Shelf, s.Price = part(have, must), part(right, ranged)
	sum, n := 0.0, 0
	for _, x := range spaces {
		if x.Counted && x.Total > 0 && x.Agreed > 0 {
			n++
			sum += min(1, x.Share()/x.Agreed)
		}
	}
	s.Space = part(sum, n)
	sum = 0
	for _, d := range shown {
		sum += map[string]float64{DisplayGood: 1, DisplayPartly: 0.5}[d.State]
	}
	s.Display = part(sum, len(shown))
	weights, total := 0.0, 0.0
	for _, w := range []struct {
		weight int64
		part   Part
	}{{x.WeightShelf, s.Shelf}, {x.WeightPrice, s.Price}, {x.WeightSpace, s.Space}, {x.WeightDisplay, s.Display}} {
		if w.part.Used {
			weights += float64(w.weight)
			total += float64(w.weight) * w.part.Value
		}
	}
	if weights > 0 {
		s.Total = total / weights
	}
	return s
}
