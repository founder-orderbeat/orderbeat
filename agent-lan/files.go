package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
)

// File exchange, for a company that cannot open Tally's port:
//
//	agent-lan export <file>   writes what is waiting to go to Tally as a file to import there
//	agent-lan import <file>   reads a file exported from Tally into OrderBeat
//
// Both run the ordinary sync against a stand-in for Tally on this computer:
// one that writes what it is sent to the file, or answers from the file.

type fileTally struct {
	cfg      Config
	out      *os.File // export: where to write
	messages int
	failed   error
	in       []xmlNode // import: the records
	parents  map[string]string
}

var (
	reTallyMessage = regexp.MustCompile(`(?is)<TALLYMESSAGE.*?</TALLYMESSAGE>`)
	reXMLDecl      = regexp.MustCompile(`(?is)^\s*<\?xml.*?\?>`)
	reAlterFrom    = regexp.MustCompile(`\$AlterID > (\d+)`)
)

const fileHead = "<ENVELOPE><HEADER><TALLYREQUEST>Import Data</TALLYREQUEST></HEADER><BODY><IMPORTDATA><REQUESTDESC><REPORTNAME>All Masters</REPORTNAME><STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY></STATICVARIABLES></REQUESTDESC><REQUESTDATA>\n"
const fileTail = "</REQUESTDATA></IMPORTDATA></BODY></ENVELOPE>\n"

func (f *fileTally) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body := string(raw)
	if strings.Contains(body, "OrderBeatCompanyInfo") {
		fmt.Fprintf(w, `<ENVELOPE><HEADER><STATUS>1</STATUS></HEADER><BODY><DATA><COMPANY><NAME>%s</NAME><GUID>%s</GUID></COMPANY></DATA></BODY></ENVELOPE>`, esc(f.cfg.CompanyName), esc(f.cfg.CompanyGUID))
		return
	}
	msgs := reTallyMessage.FindAllString(body, -1)
	if f.out != nil && len(msgs) > 0 {
		// On disk before it is marked as sent.
		for _, m := range msgs {
			if _, f.failed = f.out.WriteString(m + "\n"); f.failed != nil {
				panic(http.ErrAbortHandler)
			}
		}
		if f.failed = f.out.Sync(); f.failed != nil {
			panic(http.ErrAbortHandler)
		}
		f.messages += len(msgs)
		_, _ = w.Write([]byte(`<ENVELOPE><BODY><DATA><IMPORTRESULT><CREATED>1</CREATED></IMPORTRESULT></DATA></BODY></ENVELOPE>`))
		return
	}
	if out, ok := f.answer(body); ok {
		_, _ = w.Write(out)
		return
	}
	panic(http.ErrAbortHandler) // not something a file can answer: the sync skips it
}

// answer gives the records in the file that a request asks for.
func (f *fileTally) answer(body string) ([]byte, bool) {
	var from int64
	if m := reAlterFrom.FindStringSubmatch(body); m != nil {
		_, _ = fmt.Sscan(m[1], &from)
	}
	keep := func(xmlNode) bool { return false }
	switch {
	case f.in == nil:
		return nil, false
	case strings.Contains(body, "OrderBeatDeltaLedgers"):
		keep = func(n xmlNode) bool {
			return tagKey(n.XMLName.Local) == "LEDGER" && f.under("GROUP", child(n.Nodes, "PARENT"), "sundry debtors")
		}
	case strings.Contains(body, "<TYPE>StockItem</TYPE>") && !strings.Contains(body, "OrderBeatStock") && !strings.Contains(body, "OrderBeatDiscover"):
		keep = func(n xmlNode) bool { return tagKey(n.XMLName.Local) == "STOCKITEM" }
	case strings.Contains(body, "<TYPE>Unit</TYPE>"):
		keep, from = func(n xmlNode) bool { return tagKey(n.XMLName.Local) == "UNIT" }, 0
	default:
		kind := ""
		for _, k := range voucherKinds {
			if strings.Contains(body, "OrderBeat_"+k.stream+"<") {
				kind = k.stream
			}
		}
		if kind == "" {
			return nil, false
		}
		base := map[string]string{"VCH_SALES_ORDER": "sales order", "VCH_SALES": "sales", "VCH_RECEIPT": "receipt", "VCH_CREDIT_NOTE": "credit note"}[kind]
		keep = func(n xmlNode) bool {
			return tagKey(n.XMLName.Local) == "VOUCHER" && f.under("VOUCHERTYPE", child(n.Nodes, "VOUCHERTYPENAME"), base)
		}
	}
	var b bytes.Buffer
	b.WriteString("<ENVELOPE><BODY><DATA><COLLECTION>")
	for _, n := range f.in {
		if keep(n) && int64(TallyNumber(child(n.Nodes, "ALTERID"))) > from {
			writeNode(&b, n)
		}
	}
	b.WriteString("</COLLECTION></DATA></BODY></ENVELOPE>")
	return b.Bytes(), true
}

// under reports whether a group or voucher type is the named one, or below it
// as far as the file says.
func (f *fileTally) under(kind, name, want string) bool {
	for range 20 {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == want {
			return true
		}
		if name == "" {
			return false
		}
		name = f.parents[kind+"/"+name]
	}
	return false
}

func writeNode(b *bytes.Buffer, n xmlNode) {
	name := n.XMLName.Local
	if n.isUDF() {
		name = "UDF:" + name
	}
	b.WriteString("<" + name)
	if n.isUDF() {
		b.WriteString(` xmlns:UDF="TallyUDF"`)
	}
	for _, a := range n.Attrs {
		if a.Name.Space == "" && a.Name.Local != "xmlns" {
			b.WriteString(" " + a.Name.Local + `="`)
			_ = xml.EscapeText(b, []byte(a.Value))
			b.WriteString(`"`)
		}
	}
	b.WriteString(">")
	if len(n.Nodes) == 0 {
		_ = xml.EscapeText(b, []byte(n.Text))
	}
	for _, c := range n.Nodes {
		writeNode(b, c)
	}
	b.WriteString("</" + name + ">")
}

// decodeTallyFile turns a file saved by Tally, often UTF-16, into clean UTF-8 XML.
func decodeTallyFile(raw []byte) []byte {
	little, big := bytes.HasPrefix(raw, []byte{0xFF, 0xFE}), bytes.HasPrefix(raw, []byte{0xFE, 0xFF})
	if !little && !big && len(raw) > 3 && raw[0] == '<' && raw[1] == 0 {
		little = true
	}
	if little || big {
		u := make([]uint16, 0, len(raw)/2)
		for i := 0; i+1 < len(raw); i += 2 {
			if little {
				u = append(u, uint16(raw[i])|uint16(raw[i+1])<<8)
			} else {
				u = append(u, uint16(raw[i])<<8|uint16(raw[i+1]))
			}
		}
		raw = []byte(string(utf16.Decode(u)))
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	return cleanTallyXML(reXMLDecl.ReplaceAll(raw, nil))
}

// loadTallyFile reads the records in a file exported from Tally.
func (f *fileTally) load(raw []byte) (string, error) {
	var root xmlNode
	if err := xml.Unmarshal(decodeTallyFile(raw), &root); err != nil {
		return "", fmt.Errorf("this is not a Tally XML file: %w", err)
	}
	f.in, f.parents = []xmlNode{}, map[string]string{}
	company := ""
	var walk func([]xmlNode)
	walk = func(ns []xmlNode) {
		for _, n := range ns {
			key := tagKey(n.XMLName.Local)
			switch key {
			case "SVCURRENTCOMPANY":
				company = n.leaf()
			case "LEDGER", "STOCKITEM", "UNIT", "VOUCHER", "GROUP", "VOUCHERTYPE":
				if len(n.Nodes) == 0 {
					continue
				}
				name := child(n.Nodes, "NAME")
				if a := n.attr("NAME"); a != "" {
					name = a
				}
				if key == "GROUP" || key == "VOUCHERTYPE" {
					f.parents[key+"/"+strings.ToLower(strings.TrimSpace(name))] = child(n.Nodes, "PARENT")
					continue
				}
				// A file keeps the name as an attribute; the port sends an element.
				if child(n.Nodes, "NAME") == "" && name != "" {
					n.Nodes = append(n.Nodes, xmlNode{XMLName: xml.Name{Local: "NAME"}, Text: name})
				}
				f.in = append(f.in, n)
			default:
				walk(n.Nodes)
			}
		}
	}
	walk(root.Nodes)
	if len(f.in) == 0 {
		return "", errors.New("the file has no customers, items or vouchers in it")
	}
	return company, nil
}

// serve starts the stand-in and returns settings that point at it.
func (f *fileTally) serve() (Config, func(), error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Config{}, nil, err
	}
	srv := &http.Server{Handler: f, ErrorLog: log.New(io.Discard, "", 0), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	cfg := f.cfg
	cfg.TallyHTTPURL = "http://" + l.Addr().String()
	return cfg, func() { _ = srv.Close() }, nil
}

func runFileCommand(cfg Config, args []string) error {
	if len(args) != 2 || (args[0] != "export" && args[0] != "import") {
		return errors.New("use: agent-lan export <file.xml>, or agent-lan import <file.xml>")
	}
	if args[0] == "export" {
		return exportFile(cfg, args[1])
	}
	return importFile(cfg, args[1])
}

func exportFile(cfg Config, path string) error {
	// Never over an earlier file: it may not be imported yet.
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := fmt.Fprintf(out, fileHead, esc(cfg.CompanyName)); err != nil {
		return err
	}
	f := &fileTally{cfg: cfg, out: out}
	local, stop, err := f.serve()
	if err != nil {
		return err
	}
	defer stop()
	var alterID int64
	// New customers and items first, then the orders that wait for them.
	for before := -1; before != f.messages && f.failed == nil; {
		before = f.messages
		runSyncCycle(local, &alterID)
	}
	if _, err := out.WriteString(fileTail); err != nil {
		return err
	}
	if f.failed != nil {
		return f.failed
	}
	if f.messages == 0 {
		_ = out.Close()
		_ = os.Remove(path)
		fmt.Println("Nothing is waiting to go to Tally.")
		return nil
	}
	fmt.Printf("%d records written to %s. Import this file in Tally now and keep a copy: OrderBeat counts them as sent.\n", f.messages, path)
	return nil
}

func importFile(cfg Config, path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	f := &fileTally{cfg: cfg}
	company, err := f.load(raw)
	if err != nil {
		return err
	}
	if company != "" && !strings.EqualFold(strings.TrimSpace(company), strings.TrimSpace(cfg.CompanyName)) {
		return fmt.Errorf("this file is from the Tally company %q, not %q", company, cfg.CompanyName)
	}
	local, stop, err := f.serve()
	if err != nil {
		return err
	}
	defer stop()
	vouchersLast = time.Time{}
	var alterID int64
	pullTallyDeltas(local, fetchWatermarks(cfg), &alterID, false)
	fmt.Printf("Read %d records from %s.\n", len(f.in), path)
	return nil
}
