package app

import "github.com/imranbru99/openwork-alternative-source-code/internal/platform"

// Brand describes the product on the public pages.
var Brand = platform.Brand{
	Name:        "Onionskin",
	Tagline:     "See the folder as it will be, before anything moves",
	Description: "Onionskin puts folders of ordinary files in order on your own computer. It shows every change beforehand, keeps a journal, and can take all of it back. With a server for the team, self-hosted, in Go.",
	Repo:        "https://github.com/imranbru99/openwork-alternative-source-code",
	Features: []platform.Feature{
		{Icon: "check", Title: "Every change can be crossed out", Text: "A plan lists each file with its old and its new name and the reason. You cross out single lines, change a place, or throw the whole plan away."},
		{Icon: "clock", Title: "A way back that survives a crash", Text: "Each step is written down before it happens. If the power fails in the middle, the program knows what was done, and you go on or take it back."},
		{Icon: "search", Title: "Values with their place", Text: "Amounts, dates and numbers from spreadsheets, letters, PDFs and texts go into one table. Each cell says where it was found: page, line or cell."},
		{Icon: "shield", Title: "Rules for what stays untouched", Text: "Name files that no job may move, that it may not even look at, or that a language model never hears about. A team can add rules, but never lift yours."},
		{Icon: "bolt", Title: "Useful without a language model", Text: "Sorting, doubles, tables, letters and comparisons work by rules. A model can propose rules, places and values, and each proposal waits for your yes."},
		{Icon: "code", Title: "One file, no installation", Text: "The program is a single file for Linux, macOS and Windows. It opens in the browser you have and answers only to your own computer."},
	},
	FAQ: []platform.QA{
		{Q: "Do my files leave my computer?", A: "No. The program that reads and changes files runs on your computer. Something leaves it in three cases only: you send a question to a language model, you share a report, or you propose a recipe. The first two show you the full text before it goes."},
		{Q: "Can the program delete a file?", A: "It has no job that deletes one of your files. Doubles are moved to a folder of their own, and when a table is written over an older one, the old one is kept in the records. The only files it removes are those it has written itself, when you take a run back and they were not changed since."},
		{Q: "What if I change a file while a run is going on?", A: "Each file is checked again right before its turn. If it is not the file the plan was made for, it is left alone, and the report says so."},
		{Q: "Which files can it read?", A: "CSV, XLSX, DOCX, PDF and plain texts. From a PDF it needs real text: a scanned page without a text layer is a picture to it. Macros are never run, links to other files are never followed, and a formula counts only with the result that is stored in the file."},
		{Q: "What can the server of my team do on my computer?", A: "It can make rules stricter, offer recipes and pass on questions to models. It cannot start a job, choose a folder or read a file."},
		{Q: "What does the server see of a question to a model?", A: "The text you have approved. The server adds the key, passes the question on and does not keep it. The answer is kept, encrypted, for ten minutes, so that a lost connection does not cost you a second question."},
		{Q: "What happens when the ceiling is reached?", A: "Before a question goes out, the server sets aside the most it can cost. If that is more than what is left for the month, the question is not sent and you are told why. Afterwards the real cost is booked."},
		{Q: "Can I use it alone?", A: "Yes. The program works without a server and without an account. If you want a language model, give it the address of one, for example of a model on your own computer."},
	},
	Plans: []platform.Plan{
		{Key: "desk", Name: "Desk", Blurb: "For trying it out, or for two people who share recipes.", Price: 0, Limits: map[string]int64{"seats": 2, "requests": 200}, Perks: []string{"2 people", "200 questions a month to models", "Recipes, rules and reports"}},
		{Key: "office", Name: "Office", Blurb: "For an office that wants the same order in every folder.", Price: 2400, Limits: map[string]int64{"seats": 15, "requests": 6000}, Perks: []string{"15 people", "6,000 questions a month to models", "Ceilings for each person"}},
		{Key: "floor", Name: "Floor", Blurb: "For several offices with one set of rules.", Price: 9900, Limits: map[string]int64{"seats": 100, "requests": -1}, Perks: []string{"100 people", "No limit on questions", "Ceilings for each person"}},
	},
	Nav: []platform.NavItem{
		{Href: "/app/recipes", Label: "Recipes", Icon: "book"},
		{Href: "/app/reports", Label: "Reports", Icon: "file"},
		{Href: "/app/rules", Label: "Rules", Icon: "shield"},
		{Href: "/app/models", Label: "Models", Icon: "brain"},
		{Href: "/app/connections", Label: "Connections", Icon: "plug", Min: "manager"},
		{Href: "/app/costs", Label: "Costs", Icon: "chart"},
		{Href: "/app/devices", Label: "Computers", Icon: "cpu"},
	},
	Metrics: map[string]string{"requests": "questions to models"},
	About: []string{
		"Onionskin is the thin paper that lay under a typed letter, together with a sheet of carbon. Whatever was written on top could be read on the copy underneath. Nothing went out of the house without a trace of it staying in the drawer.",
		"This program treats a folder the same way. You see the old names and the new ones before anything moves. What was done is written down, and the way back stays open.",
		"Most of this work needs no language model. Rules are enough to find an invoice number or two equal files, and they give the same result every time. Where rules do not help, a model may make proposals. It never gets to decide.",
		"The program for your computer and the server for a team are in one repository. Both are written in Go, and you run them yourself.",
	},
	DocsIntro: "The program for your computer, the form of a recipe, and the interface for your own programs.",
	Post: platform.Post{Title: "How to tidy a shared folder without losing anything", Summary: "An order of work that lets you stop at any point, and the three mistakes that cost the most time.", Body: `Every office has a folder that nobody wants to touch. It holds six years of invoices, four versions of the price list and something called "new new final". People are not lazy. They are afraid to move the one file somebody still needs. This order of work takes that fear seriously.

Begin by looking, not by moving. How many files are there, which ones are large, which ones has nobody changed for three years? An overview takes a minute and often shows that two or three subfolders cause most of the mess. Start with one of those and leave the rest.

Then write down what must stay where it is. Signed contracts, the folder a program reads from, the spreadsheet with links into other spreadsheets. Do this before the first change, because later you will not remember to make an exception.

Set doubles aside next, and do not delete them. Files with the same contents can be found reliably, whatever their names are. Move the extra ones into a folder called "Set aside" and put a date in your calendar, two months from now. If nobody has missed anything by then, somebody can empty it with a clear conscience.

Now sort, one kind of document at a time. Invoices are a good start, since each has a date, a number and a sender. Put the date first in the name, written as year, month, day. Then the list is in the right order in every program and in every country. Leave out words that say nothing, such as "scan" or "copy".

The first mistake that costs time is a scheme with too many levels. If you have to think about where something belongs, your colleagues will guess, and they will guess differently. Two levels are enough for most offices: what it is, and which year.

The second is to trust a file name. "Contract_signed" may be the draft. Look inside, or let a program look inside and show you the line it relied on.

The third is to do it on a Friday afternoon without telling anybody. Say what will change, show the list of old and new names, and wait a day. Somebody will know that one file has to stay. It is the cheapest objection you will ever get.

And keep the list afterwards. When a colleague asks where the old price list went, the answer should take you ten seconds.`},
}
