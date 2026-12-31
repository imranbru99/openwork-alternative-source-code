package app

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/job"
	"github.com/imranbru99/openwork-alternative-source-code/internal/platform"
)

// Seed fills the demo workspace. The office of Marlow Event Hire, its suppliers and its files are invented.
func Seed(a *platform.App, ws, owner int64) error {
	now := time.Now()
	ago := func(d time.Duration) int64 { return now.Add(-d).Unix() }
	who := func(n string) int64 { return a.DB.Int("SELECT id FROM users WHERE email=?", n+"@demo.test") }
	olivia, mahin, elena, victor := owner, who("manager"), who("editor"), who("viewer")
	var bad error
	put := func(table string, r Row) int64 {
		if bad != nil {
			return 0
		}
		id, err := a.DB.Insert(table, r)
		if err != nil {
			bad = fmt.Errorf("demo data for %s: %w", table, err)
		}
		return id
	}
	rec := func(table string, by int64, d time.Duration, r Row) int64 {
		r["workspace_id"], r["created_by"], r["created_at"], r["updated_at"] = ws, by, ago(d), ago(d)
		return put(table, r)
	}
	const day = 24 * time.Hour
	con := rec("connections", mahin, 40*day, Row{"title": "Rented models", "url": "https://models.example.com/v1", "secret": "", "state": "active"})
	own := rec("connections", mahin, 38*day, Row{"title": "Machine in the store room", "url": "https://store-room.example.com/v1", "secret": "", "state": "active"})
	rec("models", mahin, 40*day, Row{"label": "careful", "connection": con, "model": "large-text", "about": "For jobs with many conditions", "window": 200000, "max_out": 8000, "price_in": 300, "price_out": 1500, "state": "active"})
	rec("models", mahin, 40*day, Row{"label": "quick", "connection": con, "model": "small-text", "about": "For places and short letters", "window": 128000, "max_out": 4000, "price_in": 25, "price_out": 125, "state": "active"})
	rec("models", mahin, 38*day, Row{"label": "in-house", "connection": own, "model": "open-text-24b", "about": "For values from files that must not leave the house", "window": 32000, "max_out": 4000, "price_in": 0, "price_out": 0, "state": "active"})
	for i, r := range [][3]string{
		{"Contracts/**", "read", "Signed papers keep their place and their name"},
		{"Staff/**", "never", "Only Olivia works in this folder"},
		{"Customers.csv", "private", "Addresses of customers do not go to a model"},
		{"*.key", "never", "The till looks for its key here"},
		{"Accounts/2025/**", "read", "This year is closed and with the tax adviser"},
	} {
		rec("rules", mahin, time.Duration(39-i)*day, Row{"pattern": r[0], "say": r[1], "note": r[2]})
	}

	recipe := func(name string, by int64, d time.Duration, live int64) int64 {
		return put("recipes", Row{"workspace_id": ws, "user_id": by, "name": name, "live": live, "created_at": ago(d)})
	}
	version := func(id, n, by, dec int64, d time.Duration, status, say string, j job.Job) {
		if err := j.Check(); err != nil && bad == nil {
			bad = fmt.Errorf("demo recipe %s: %w", j.Title, err)
		}
		b, _ := json.Marshal(j)
		r := Row{"recipe_id": id, "n": n, "user_id": by, "kind": j.Kind, "about": j.About, "job": string(b), "status": status, "say": say, "created_at": ago(d)}
		if dec > 0 {
			r["decided_by"], r["decided_at"] = dec, ago(d-3*time.Hour)
		}
		put("versions", r)
	}
	fields := []job.Field{{Name: "Supplier", After: []string{"Supplier"}, Kind: "text"}, {Name: "Billed", After: []string{"Date"}, Kind: "date"}, {Name: "No", After: []string{"Invoice no"}, Kind: "word"}}
	file := func(to string, only ...string) job.Job {
		return job.Job{Kind: "sort", Title: "File the invoices", About: "Puts invoices from the inbox into a folder for each supplier and names them by date and number.", Only: only,
			Sort: &job.Sort{Fields: fields, Rules: []job.Rule{{Words: []string{"invoice"}, To: to, As: "{Billed} {No}"}}}}
	}
	iv := recipe("File the invoices", elena, 34*day, 2)
	version(iv, 1, elena, mahin, 34*day, "approved", "", file("Invoices"))
	version(iv, 2, elena, mahin, 20*day, "approved", "Good, now nobody has to search in one long list.", file("Invoices/{Supplier}", "Inbox/**"))
	next := file("Invoices/{Supplier}", "Inbox/**")
	next.Sort.Rules = append(next.Sort.Rules, job.Rule{Name: []string{"IMG_*"}, Type: "pictures", To: "Pictures/{year}-{month}"})
	version(iv, 3, elena, 0, 5*time.Hour, "waiting", "", next)
	mt := recipe("Totals of a month", mahin, 27*day, 1)
	version(mt, 1, mahin, olivia, 27*day, "approved", "", job.Job{Kind: "collect", Title: "Totals of a month", About: "One table with supplier, number, date and total of all invoices of a month, for the accounts.", Only: []string{"Invoices/**/{?Month}*"},
		Questions: []job.Question{{Key: "Month", Text: "Which month, for example 2026-03?", Kind: "text"}},
		Collect:   &job.Collect{Fields: append(append([]job.Field{}, fields...), job.Field{Name: "Total", After: []string{"Total due"}, Kind: "amount"}), Sum: true, Out: "Accounts/Totals {?Month}.xlsx"}})
	cf := recipe("Confirm the deposits", olivia, 22*day, 1)
	version(cf, 1, olivia, mahin, 22*day, "approved", "", job.Job{Kind: "fill", Title: "Confirm the deposits", About: "Writes one letter for each customer in the list. Look at the empty fields before you send them.", Fill: &job.Fill{Template: "Confirmation.docx", Table: "Customers.csv", Out: "Letters/{Name}"}})
	db := recipe("Set doubles aside", mahin, 2*day, 0)
	version(db, 1, mahin, 0, 2*day, "draft", "", job.Job{Kind: "doubles", Title: "Set doubles aside", About: "For the folders from the old computer.", Only: []string{"Old computer/**"}, Doubles: &job.Doubles{Keep: "oldest", To: "Set aside", Versions: true}})

	report := func(by int64, d time.Duration, device, title, kind string, good, not int, text string, lines ...string) int64 {
		b, _ := json.Marshal(append([]string{}, lines...))
		return put("reports", Row{"workspace_id": ws, "user_id": by, "device": device, "title": title, "kind": kind, "done_at": ago(d + 10*time.Minute), "good": good, "bad": not, "text": text, "lines": string(b), "created_at": ago(d)})
	}
	report(olivia, 16*day, "olivia-laptop", "Confirm the deposits", "fill", 4, 0, "Judit Varga has no street in the list. I have asked, and her letter follows.",
		"new: Letters/Rosa Lindqvist.docx", "new: Letters/Tom Abara.docx", "new: Letters/Sam Okoye.docx", "new: Letters/Ines Duarte.docx")
	report(mahin, 9*day, "front-desk", "Look over the folder", "overview", 1, 0, "A list of everything on the old computer, before we take it apart.")
	id := report(elena, 3*time.Hour, "elena-laptop", "File the invoices", "sort", 6, 1, "Two bills are left in the inbox: FT-93, which somebody had open, and one from Harbour Glassworks that has no number where the others have it.",
		"Inbox/scan0041.pdf → Invoices/Northgate Linen Service/2026-02-03 NL-1187.pdf",
		"Inbox/scan0042.pdf → Invoices/Harbour Glassworks/2026-02-18 2026-044.pdf",
		"Inbox/scan0043.pdf → Invoices/Northgate Linen Service/2026-03-04 NL-1203.pdf",
		"Inbox/Document (3).txt → Invoices/Fenwick Transport/2026-03-10 FT-88.txt",
		"Inbox/CornerPrint.xlsx → Invoices/Corner Print Shop/2026-03-19 CP-2290.xlsx",
		"Inbox/invoice_final.docx → Invoices/Oakfield Tables and Chairs/2026-03-27 OF-501.docx",
		"Inbox/scan0047.txt → Invoices/Fenwick Transport/2026-05-04 FT-93.txt (not done: the file was changed since the plan was made)")
	put("remarks", Row{"report_id": id, "user_id": mahin, "text": "FT-93 was me, I had it open to correct the address. You can take it now.", "created_at": ago(2 * time.Hour)})
	put("remarks", Row{"report_id": id, "user_id": olivia, "text": "I call Harbour Glassworks on Thursday anyway and ask them to print the number at the top.", "created_at": ago(80 * time.Minute)})

	for i, d := range []struct {
		by   int64
		name string
		seen time.Duration
	}{{mahin, "front-desk", 40 * time.Minute}, {elena, "elena-laptop", 6 * time.Minute}, {elena, "elena-home", 5 * day}, {olivia, "olivia-laptop", 27 * time.Hour}, {victor, "warehouse", 2 * day}} {
		put("devices", Row{"workspace_id": ws, "user_id": d.by, "name": d.name, "key": platform.Hash(platform.Token(24)), "created_at": ago(time.Duration(39-i) * day), "seen_at": ago(d.seen)})
	}
	put("policies", Row{"workspace_id": ws, "ceiling": 500, "alone": 1, "names": 0})
	put("ceilings", Row{"workspace_id": ws, "user_id": elena, "amount": 1000})

	// questions of this month, also on its first day
	from := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	span := now.Sub(from)
	n := 0
	for _, x := range []struct {
		by           int64
		model        string
		times        int
		in, out      int64
		cin, cout    int64
		device, step int64
	}{{elena, "careful", 21, 9000, 700, 300, 1500, 2, 610}, {elena, "quick", 34, 5200, 420, 25, 125, 2, 190}, {mahin, "careful", 9, 8100, 640, 300, 1500, 1, 700}, {mahin, "in-house", 18, 7400, 520, 0, 0, 1, 90}, {olivia, "quick", 7, 2100, 380, 25, 125, 4, 120}} {
		for i := range x.times {
			n++
			in, out := x.in+int64(i*37%23)*x.step, x.out+int64(i*29%17)*23
			at := from.Add(span * time.Duration(i+1) / time.Duration(x.times+1)).Unix()
			cost := price(in, x.cin) + price(out, x.cout)
			put("asks", Row{"workspace_id": ws, "user_id": x.by, "device_id": x.device, "rid": fmt.Sprintf("demo-question-%06d", n), "month": month(now), "model": x.model, "status": "done", "reserved": cost, "cost": cost, "tokens_in": in, "tokens_out": out, "created_at": at, "ended_at": at + 20})
		}
	}
	if bad == nil {
		a.Meter(ws, "requests", int64(n))
	}
	return bad
}
