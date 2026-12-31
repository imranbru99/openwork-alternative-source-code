package value

import "testing"

func TestAmounts(t *testing.T) {
	for _, c := range []struct{ in, dec, want, unit string }{
		{"1234.50", "", "1234.50", ""}, {"1,234.50", "", "1234.50", ""}, {"1.234,50 €", "", "1234.50", "EUR"}, {"€1 234,5", "", "1234.5", "EUR"},
		{"$ (45.00)", "", "-45.00", "USD"}, {"(45.00)", "", "-45.00", ""}, {"-12", "", "-12", ""}, {"12-", "", "-12", ""}, {"USD 9.99", "", "9.99", "USD"}, {"9,99 EUR", "", "9.99", "EUR"},
		{"1'234.00 CHF", "", "1234.00", "CHF"}, {"1,234,567", "", "1234567", ""}, {"12,34,567.00", "", "1234567.00", ""}, {"0,125", "", "0.125", ""}, {"1.234", ",", "1234", ""}, {"1.234", ".", "1.234", ""},
		{"1\u202f234,50\u00a0€", "", "1234.50", "EUR"}, {"\u2212 5", "", "-5", ""}, {".5", "", "0.5", ""}, {"19 %", "", "19", "%"}, {"99999999999999999999.01", "", "99999999999999999999.01", ""}, {"1234,567", "", "1234.567", ""},
	} {
		a, ok := ParseAmount(c.in, Style{Decimal: c.dec})
		if !ok || a.String() != c.want || a.Unit != c.unit || a.Doubt != "" {
			t.Errorf("%q: %v %q %q %q", c.in, ok, a.String(), a.Unit, a.Doubt)
		}
	}
	for _, s := range []string{"", "abc", "1.2.3", "2026-12-31", "1,2,3", "12.12.2026", "1.234,5,6", "1 2 3", "10:30", "1,23,4", "--", "€", "1e5", "+49 170 12", "٣"} {
		if a, ok := ParseAmount(s, Style{}); ok {
			t.Errorf("%q was read as %s", s, a)
		}
	}
	if a, ok := ParseAmount("1,234", Style{}); !ok || a.Doubt == "" {
		t.Error("1,234 can be read in two ways")
	}
}

func TestSumIsExact(t *testing.T) {
	s := Zero()
	for range 10 {
		a, _ := ParseAmount("0.1", Style{})
		s = s.Add(a.Dec)
	}
	b, _ := ParseAmount("-100000000000000000.05", Style{})
	if s.String() != "1.0" || s.Add(b.Dec).String() != "-99999999999999999.05" || s.Cmp(b.Dec) != 1 {
		t.Error(s, s.Add(b.Dec))
	}
}

func TestFloat(t *testing.T) {
	for in, want := range map[string]string{"0.1": "0.1", "1234.5": "1234.5", "0.30000000000000004": "0.3", "1E+3": "1000", "1.5e-7": "0.00000015", "-2.50": "-2.5", "100": "100", "44562.999999999993": "44563", "123456789012345": "123456789012345", "1.23e20": "123000000000000000000"} {
		if d, ok := Float(in); !ok || d.String() != want {
			t.Errorf("%s: %s", in, d)
		}
	}
	for _, s := range []string{"NaN", "Inf", "1e999", "x", ""} {
		if _, ok := Float(s); ok {
			t.Errorf("%s was accepted", s)
		}
	}
}

func TestDates(t *testing.T) {
	for _, c := range []struct{ in, order, want string }{
		{"2026-03-04", "", "2026-03-04"}, {"2026/3/4", "", "2026-03-04"}, {"20260304", "", "2026-03-04"}, {"04.03.2026", "", "2026-03-04"}, {"4.3.26", "", "2026-03-04"},
		{"31/12/2026", "", "2026-12-31"}, {"12/31/2026", "", "2026-12-31"}, {"03/04/2026", "day", "2026-04-03"}, {"03/04/2026", "month", "2026-03-04"}, {"05/05/2026", "", "2026-05-05"},
		{"4 March 2026", "", "2026-03-04"}, {"4. März 2026", "", "2026-03-04"}, {"March 4, 2026", "", "2026-03-04"}, {"4th Mar 2026", "", "2026-03-04"}, {"1er août 2026", "", "2026-08-01"}, {"4 de mayo de 2026", "", "2026-05-04"}, {"29.02.2024", "", "2024-02-29"}, {"4-Mar-26", "", "2026-03-04"},
	} {
		d, ok := ParseDate(c.in, Style{Order: c.order})
		if !ok || d.ISO() != c.want || d.Doubt != "" {
			t.Errorf("%q: %v %s %q", c.in, ok, d.ISOOr(), d.Doubt)
		}
	}
	for _, s := range []string{"29.02.2025", "2026-13-01", "31.04.2026", "1.2.3", "4 Foo 2026", "20261399", "99999999", "12/2026", "192.168.10.20", "March"} {
		if d, ok := ParseDate(s, Style{}); ok {
			t.Errorf("%q was read as %s", s, d.ISO())
		}
	}
	if d, ok := ParseDate("03/04/2026", Style{}); !ok || d.Doubt == "" {
		t.Error("03/04/2026 can be read in two ways")
	}
	for in, want := range map[string]string{"scan 2026-03-04 b": "2026-03-04", "Invoice_20260304": "2026-03-04", "IMG120260304": "", "due 04.03.2026.": "2026-03-04", "No 4711, 5 May 2026": "2026-05-05", "tel 12.04.03.2026": "", "": ""} {
		d, _ := FindDate(in, Style{})
		if d.ISOOr() != want {
			t.Errorf("%q: %q", in, d.ISOOr())
		}
	}
}
