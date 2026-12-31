// Package example writes a folder with invented files, to try the program with.
package example

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/imranbru99/openwork-alternative-source-code/internal/doc"
)

type file struct {
	name string
	day  string
	body []byte
}

func letter(lines ...string) []byte {
	var b strings.Builder
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	for _, l := range lines {
		if cs := strings.Split(l, "|"); len(cs) > 1 {
			b.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="0" w:type="auto"/></w:tblPr><w:tblGrid><w:gridCol w:w="4500"/><w:gridCol w:w="4500"/></w:tblGrid><w:tr>`)
			for _, c := range cs {
				b.WriteString(`<w:tc><w:p><w:r><w:t xml:space="preserve">` + esc.Replace(c) + `</w:t></w:r></w:p></w:tc>`)
			}
			b.WriteString(`</w:tr></w:tbl>`)
			continue
		}
		b.WriteString(`<w:p><w:r><w:t xml:space="preserve">` + esc.Replace(l) + `</w:t></w:r></w:p>`)
	}
	return pack("word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`+b.String()+`</w:body></w:document>`,
		"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`)
}

func pack(parts ...string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(parts); i += 2 {
		if w, err := z.CreateHeader(&zip.FileHeader{Name: parts[i], Method: zip.Deflate, Modified: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)}); err == nil {
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" + parts[i+1]))
		}
	}
	_ = z.Close()
	return b.Bytes()
}

// page is a PDF with one page of plain lines.
func page(lines ...string) []byte {
	esc := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`)
	s := "BT /F1 12 Tf 60 780 Td 20 TL\n"
	for _, l := range lines {
		s += "(" + esc.Replace(l) + ") Tj T*\n"
	}
	s += "ET"
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(s), s), "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>"}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	at := []int{}
	for i, o := range objs {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, a := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", a)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return b.Bytes()
}

func files() []file {
	bill := func(from, no, date, total string) []string {
		return []string{"Supplier: " + from, "", "Invoice", "Invoice no: " + no, "Date: " + date, "Bill to: Marlow Event Hire", "", "Total due: " + total}
	}
	txt := func(l []string) []byte { return []byte(strings.Join(l, "\r\n") + "\r\n") }
	sheet, _ := doc.WriteXLSX([]doc.OutSheet{{Name: "Invoice", Rows: [][]doc.Out{
		{{Text: "Supplier"}, {Text: "Corner Print Shop"}}, {{Text: "Invoice no"}, {Text: "CP-2290"}}, {{Text: "Date"}, {Text: "2026-03-19", Kind: doc.Day}}, {{Text: "Item"}, {Text: "Banners and menus"}}, {{Text: "Total due"}, {Text: "268.4", Kind: doc.Number}},
	}}})
	guests := "Name,Company,Street,City,Event,Date,Deposit\r\nRosa Lindqvist,Lindqvist Bakery,4 Mill Lane,Harwick,Summer opening,2026-06-12,300.00\r\nTom Abara,Abara & Sons,19 Quay Street,Port Ellis,Anniversary dinner,2026-06-20,450.00\r\nJudit Varga,Varga Studio,,Harwick,Gallery night,2026-07-03,180.00\r\nSam Okoye,Okoye Dental,77 Hill Road,Brenfield,Staff party,2026-07-10,250.00\r\nInes Duarte,Duarte Travel,8 Station Square,Port Ellis,Product launch,2026-07-18,600.00\r\n"
	photo := func(n int) []byte { return bytes.Repeat([]byte(fmt.Sprintf("invented picture %d ", n)), 900*n) }
	v1 := []string{"Rental agreement", "The customer rents the items on the attached list.", "The deposit is 20 percent of the price.", "Items are returned by noon of the following day.", "Late returns cost 25 euros for each day."}
	v2 := []string{"Rental agreement", "The customer rents the items on the attached list.", "The deposit is 30 percent of the price.", "Items are returned by noon of the following day.", "Late returns cost 40 euros for each day.", "Broken glass is charged at its price."}
	return []file{
		{"Inbox/scan0041.pdf", "2026-02-05", page(bill("Northgate Linen Service", "NL-1187", "3 February 2026", "EUR 412.50")...)},
		{"Inbox/scan0042.pdf", "2026-02-20", page(bill("Harbour Glassworks", "2026-044", "18 February 2026", "EUR 1,260.00")...)},
		{"Inbox/scan0043.pdf", "2026-03-06", page(bill("Northgate Linen Service", "NL-1203", "4 March 2026", "EUR 398.00")...)},
		{"Inbox/Document (3).txt", "2026-03-11", txt(bill("Fenwick Transport", "FT-88", "10.03.2026", "215,00 EUR"))},
		{"Inbox/invoice_final.docx", "2026-03-28", letter("Invoice", "Supplier|Oakfield Tables and Chairs", "Invoice no|OF-501", "Date|27 March 2026", "Bill to|Marlow Event Hire", "Total due|EUR 1,845.90")},
		{"Inbox/CornerPrint.xlsx", "2026-03-19", sheet},
		{"Inbox/scan0047.txt", "2026-04-08", txt(bill("Fenwick Transport", "FT-93", "04/05/2026", "240,00 EUR"))},
		{"Inbox/scan0048.txt", "2026-04-09", txt([]string{"Harbour Glassworks", "", "Invoice 2026-071 of 9 April 2026", "Forty wine glasses, engraved", "Please pay 318.20 euros within 14 days."})},
		{"Inbox/IMG_2291.jpg", "2026-05-02", photo(1)}, {"Inbox/IMG_2292.jpg", "2026-05-02", photo(2)}, {"Inbox/IMG_2292 (1).jpg", "2026-05-03", photo(2)},
		{"Inbox/notes from the phone call.txt", "2026-04-22", []byte("Rosa wants the long tables near the oven door.\nAsk Tom about parking for the van.\n")},
		{"Inbox/price list.csv", "2026-01-12", []byte("Item;Price for a day\r\nRound table;14,00\r\nFolding chair;2,20\r\nWine glass;0,35\r\n")},
		{"Customers.csv", "2026-05-20", []byte(guests)},
		{"Confirmation.docx", "2026-05-20", letter("Marlow Event Hire", "", "Dear {{Name}},", "thank you for choosing us for your event: {{Event}}. We bring everything on {{Date}} to {{Street}}, {{City}}.", "Your deposit of {{Deposit}} euros has arrived.", "", "Kind regards", "Olivia Owner")},
		{"Contracts/Rental agreement 2025.docx", "2025-01-08", letter(v1...)}, {"Contracts/Rental agreement 2026.docx", "2026-01-09", letter(v2...)},
		{"Contracts/Rental agreement 2026 draft.docx", "2025-12-18", letter(append(v1[:4:4], "Late returns cost 40 euros for each day.")...)},
		{"Old computer/Documents/price list.csv", "2026-01-12", []byte("Item;Price for a day\r\nRound table;14,00\r\nFolding chair;2,20\r\nWine glass;0,35\r\n")},
		{"Old computer/Documents/price list old.csv", "2025-01-10", []byte("Item;Price for a day\r\nRound table;13,00\r\nFolding chair;2,00\r\n")},
		{"Old computer/Pictures/tent.jpg", "2024-08-17", photo(3)}, {"Old computer/Pictures/tent copy.jpg", "2024-08-19", photo(3)},
	}
}

// Write creates the folder. It must not exist yet, or be empty.
func Write(dir string) error {
	if es, err := os.ReadDir(dir); err == nil && len(es) > 0 {
		return errors.New("the folder for the example exists and is not empty: " + dir)
	}
	for _, f := range files() {
		p := filepath.Join(dir, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, f.body, 0o644); err != nil {
			return err
		}
		t, err := time.ParseInLocation("2006-01-02 15", f.day+" 12", time.Local)
		if err != nil {
			return err
		}
		if err := os.Chtimes(p, t, t); err != nil {
			return err
		}
	}
	return nil
}
