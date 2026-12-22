package domain

import (
	"math"
	"testing"
)

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.01 {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestScore(t *testing.T) {
	x := Settings{WeightShelf: 40, WeightPrice: 20, WeightSpace: 20, WeightDisplay: 20}
	checks := []Check{
		{Must: true, State: OnShelf, Price: 249, PriceMin: 199, PriceMax: 229},
		{Must: true, State: OutOfShelf, PriceMin: 99, PriceMax: 119},
		{Must: true, State: NotListed},
		{State: NotListed}, // nice to have: its absence costs nothing
		{State: OnShelf, Price: 1000, PriceMin: 900, PriceMax: 1200},
	}
	spaces := []Space{{Agreed: 30, Counted: true, Total: 20, Own: 3}, {Agreed: 20, Counted: true, Total: 10, Own: 9}}
	s := score(x, checks, spaces, []DisplayCheck{{State: DisplayPartly}, {State: DisplayMissing}})
	near(t, "shelf", s.Shelf.Value, 100.0/3)
	near(t, "price", s.Price.Value, 50)
	near(t, "space", s.Space.Value, 75) // half of the agreement and more than all of it
	near(t, "display", s.Display.Value, 25)
	near(t, "total", s.Total, 0.4*100/3+0.2*50+0.2*75+0.2*25)

	// Without prices, space and displays only the shelf counts.
	s = score(x, []Check{{Must: true, State: OnShelf}, {Must: true, State: OutOfShelf}}, nil, nil)
	if s.Price.Used || s.Space.Used || s.Display.Used {
		t.Errorf("parts without anything to judge are used: %+v", s)
	}
	near(t, "total of one part", s.Total, 50)
	near(t, "nothing at all", score(x, nil, nil, nil).Total, 0)
}

func TestMetres(t *testing.T) {
	near(t, "one degree of latitude", metres(0, 0, 1, 0)/1000, 111.19)
	near(t, "across the date line", metres(0, 179.5, 0, -179.5)/1000, 111.19)
	near(t, "same place", metres(48.1, 11.5, 48.1, 11.5), 0)
}

func TestParseStores(t *testing.T) {
	lines, err := ParseStores([]byte("\ufeffname;code;format;latitude;longitude\r\nShop;S1;Kiosk;48,1;11,5\r\n"))
	if err != nil || len(lines) != 1 || lines[0].Code != "S1" || lines[0].Lat != "48,1" {
		t.Errorf("got %+v, %v", lines, err)
	}
	if _, err := ParseStores([]byte("code,name\nA,B")); err == nil {
		t.Error("a file without the format column was accepted")
	}
}
