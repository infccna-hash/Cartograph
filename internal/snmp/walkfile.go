package snmp

// Walk files: a plain-text recording of SNMP answers.
//
// The format is the output of the net-snmp tool with numeric OIDs:
//
//	snmpbulkwalk -v2c -c <community> -On <ip> 1.3.6.1.2.1.1
//
// which prints lines like
//
//	.1.3.6.1.2.1.1.5.0 = STRING: "R1.lab.local"
//	.1.3.6.1.2.1.2.2.1.8.1 = INTEGER: up(1)
//	.1.3.6.1.2.1.2.2.1.6.1 = Hex-STRING: 50 00 00 01 00 00
//
// Cartograph reads that format, and writes it too (with --record), so a
// recording made by either tool can be replayed later. Replaying recorded
// answers is how we test discovery logic without the real lab, and how a
// real lab run becomes a regression test ("test on real scenarios").

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// entryStart matches the beginning of a new varbind line: ".1.3.6... = rest".
var entryStart = regexp.MustCompile(`^\s*(\.?[0-9]+(?:\.[0-9]+)*)\s+=\s?(.*)$`)

// symbolicStart catches a walk recorded WITHOUT -On ("SNMPv2-MIB::sysName.0 = ...").
var symbolicStart = regexp.MustCompile(`^\s*[A-Za-z][A-Za-z0-9-]*::\S+\s+=`)

// ParseWalk reads walk-file text and returns its varbinds in file order.
// Lines it cannot understand are reported as errors with their line number,
// rather than silently dropped.
func ParseWalk(r io.Reader) ([]Varbind, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024) // long sysDescr lines are fine

	var out []Varbind
	var curOID, curRaw string
	curLine, lineNo := 0, 0
	have := false

	flush := func() error {
		if !have {
			return nil
		}
		have = false
		vb, keep, err := parseValue(curOID, curRaw)
		if err != nil {
			return fmt.Errorf("line %d: %w", curLine, err)
		}
		if keep {
			out = append(out, vb)
		}
		return nil
	}

	for sc.Scan() {
		lineNo++
		line := sc.Text()
		if strings.TrimSpace(line) == "" && !have {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), "#") && !have {
			continue // comment line
		}
		if m := entryStart.FindStringSubmatch(line); m != nil && !insideOpenQuote(curRaw, have) {
			if err := flush(); err != nil {
				return nil, err
			}
			curOID, curRaw, curLine, have = NormalizeOID(m[1]), m[2], lineNo, true
			continue
		}
		if symbolicStart.MatchString(line) {
			return nil, fmt.Errorf("line %d: OID is not numeric; record walks with the -On option", lineNo)
		}
		if !have {
			return nil, fmt.Errorf("line %d: unexpected text before the first OID: %q", lineNo, line)
		}
		// A continuation line: long Hex-STRINGs and multi-line STRINGs wrap.
		curRaw += "\n" + line
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return out, nil
}

// insideOpenQuote reports whether a STRING value has an opening quote but no
// closing quote yet, so the next line belongs to it even if it looks like an OID.
func insideOpenQuote(raw string, have bool) bool {
	if !have {
		return false
	}
	t := strings.TrimSpace(raw)
	if !strings.HasPrefix(t, "STRING:") {
		return false
	}
	v := strings.TrimSpace(strings.TrimPrefix(t, "STRING:"))
	if !strings.HasPrefix(v, `"`) {
		return false
	}
	_, closed := unquote(v)
	return !closed
}

// parseValue turns "TYPE: value" into a Varbind. keep=false means the line is
// valid but carries no value (e.g. "No Such Object available").
func parseValue(oid, raw string) (Varbind, bool, error) {
	raw = strings.TrimSpace(raw)
	vb := Varbind{OID: oid}

	if raw == `""` {
		vb.Kind, vb.Type, vb.Bytes = KindOctets, "STRING", []byte{}
		return vb, true, nil
	}
	if strings.HasPrefix(raw, "No Such") || strings.HasPrefix(raw, "No more variables") {
		return vb, false, nil
	}

	typ, val, ok := strings.Cut(raw, ":")
	if !ok {
		return vb, false, fmt.Errorf("OID %s: no type in %q", oid, raw)
	}
	typ, val = strings.TrimSpace(typ), strings.TrimSpace(val)
	vb.Type = typ

	switch typ {
	case "STRING":
		vb.Kind = KindOctets
		if strings.HasPrefix(val, `"`) {
			s, closed := unquote(val)
			if !closed {
				return vb, false, fmt.Errorf("OID %s: unterminated string", oid)
			}
			vb.Bytes = []byte(s)
		} else {
			vb.Bytes = []byte(val)
		}
	case "Hex-STRING":
		b, err := hex.DecodeString(strings.Join(strings.Fields(val), ""))
		if err != nil {
			return vb, false, fmt.Errorf("OID %s: bad hex: %w", oid, err)
		}
		vb.Kind, vb.Bytes = KindOctets, b
	case "INTEGER":
		// "up(1)" when MIBs are loaded, or "1" with -Oe.
		if i := strings.LastIndex(val, "("); i >= 0 && strings.HasSuffix(val, ")") {
			val = val[i+1 : len(val)-1]
		}
		n, err := strconv.ParseInt(strings.Fields(val + " ")[0], 10, 64)
		if err != nil {
			return vb, false, fmt.Errorf("OID %s: bad INTEGER %q", oid, val)
		}
		vb.Kind, vb.Int = KindInt, n
	case "Counter32", "Counter64", "Gauge32", "Unsigned32", "UInteger32":
		n, err := strconv.ParseUint(strings.Fields(val + " ")[0], 10, 64)
		if err != nil {
			return vb, false, fmt.Errorf("OID %s: bad %s %q", oid, typ, val)
		}
		vb.Kind, vb.Uint = KindUint, n
	case "Timeticks":
		// "(123456) 0:20:34.56": the number in parentheses is hundredths of a second.
		open, close := strings.Index(val, "("), strings.Index(val, ")")
		if open < 0 || close < open {
			return vb, false, fmt.Errorf("OID %s: bad Timeticks %q", oid, val)
		}
		n, err := strconv.ParseUint(val[open+1:close], 10, 64)
		if err != nil {
			return vb, false, fmt.Errorf("OID %s: bad Timeticks %q", oid, val)
		}
		vb.Kind, vb.Uint = KindUint, n
	case "OID":
		vb.Kind, vb.Text = KindOID, NormalizeOID(val)
	case "IpAddress":
		vb.Kind, vb.Text = KindIP, val
	case "Network Address":
		b, err := hex.DecodeString(strings.ReplaceAll(val, ":", ""))
		if err != nil || len(b) != 4 {
			return vb, false, fmt.Errorf("OID %s: bad Network Address %q", oid, val)
		}
		vb.Kind, vb.Text = KindIP, fmt.Sprintf("%d.%d.%d.%d", b[0], b[1], b[2], b[3])
	default:
		vb.Kind, vb.Text = KindUnknown, val
	}
	return vb, true, nil
}

// unquote reads a net-snmp quoted string, which escapes " and \ with a
// backslash. closed=false means the closing quote was not found.
func unquote(v string) (string, bool) {
	var b strings.Builder
	for i := 1; i < len(v); i++ {
		c := v[i]
		if c == '\\' && i+1 < len(v) {
			i++
			b.WriteByte(v[i])
			continue
		}
		if c == '"' {
			return b.String(), true
		}
		b.WriteByte(c)
	}
	return b.String(), false
}

// WriteWalk writes varbinds in the same format ParseWalk reads.
func WriteWalk(w io.Writer, vbs []Varbind) error {
	bw := bufio.NewWriter(w)
	for _, vb := range vbs {
		if _, err := fmt.Fprintf(bw, ".%s = %s\n", vb.OID, formatValue(vb)); err != nil {
			return err
		}
	}
	return bw.Flush()
}

func formatValue(vb Varbind) string {
	switch vb.Kind {
	case KindOctets:
		if len(vb.Bytes) == 0 {
			return `""`
		}
		if isPrintable(vb.Bytes) {
			s := strings.ReplaceAll(string(vb.Bytes), `\`, `\\`)
			s = strings.ReplaceAll(s, `"`, `\"`)
			return `STRING: "` + s + `"`
		}
		parts := make([]string, len(vb.Bytes))
		for i, c := range vb.Bytes {
			parts[i] = fmt.Sprintf("%02X", c)
		}
		return "Hex-STRING: " + strings.Join(parts, " ")
	case KindInt:
		return fmt.Sprintf("INTEGER: %d", vb.Int)
	case KindUint:
		typ := vb.Type
		if typ == "" {
			typ = "Gauge32"
		}
		if typ == "Timeticks" {
			return fmt.Sprintf("Timeticks: (%d)", vb.Uint)
		}
		return fmt.Sprintf("%s: %d", typ, vb.Uint)
	case KindOID:
		return "OID: ." + vb.Text
	case KindIP:
		return "IpAddress: " + vb.Text
	default:
		typ := vb.Type
		if typ == "" {
			typ = "Opaque"
		}
		return typ + ": " + vb.Text
	}
}
