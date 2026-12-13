package topology

import (
	"fmt"
	"regexp"
	"strings"
)

// Rendering: turn a Topology into a diagram description.
//
//   - Mermaid: paste into any Markdown viewer that supports it (GitHub does),
//     or https://mermaid.live.
//   - Graphviz DOT: `dot -Tsvg topology.dot -o topology.svg`
//     (sudo apt install graphviz).
//
// Line styles carry the confidence level, so a glance shows what is proven:
//
//	verified link  ───── solid, thick
//	reported link  ─ ─ ─ dashed
//	segment member ····· dotted (inferred)

var unsafeID = regexp.MustCompile(`[^A-Za-z0-9_]`)

func nodeID(id string) string { return "n_" + unsafeID.ReplaceAllString(id, "_") }

func segID(network string) string { return "s_" + unsafeID.ReplaceAllString(network, "_") }

// mermaidText escapes text for a Mermaid label (quotes are not allowed inside).
func mermaidText(s string) string { return strings.ReplaceAll(s, `"`, "'") }

// Mermaid renders a flowchart.
func Mermaid(t *Topology) string {
	var b strings.Builder
	b.WriteString("%% Cartograph topology, generated " + t.GeneratedAt + "\n")
	b.WriteString("%% solid = verified link, dashed = reported link, dotted = inferred subnet membership\n")
	b.WriteString("flowchart LR\n")
	b.WriteString("  classDef verified fill:#e6f4ea,stroke:#1e8e3e,stroke-width:2px\n")
	b.WriteString("  classDef reported fill:#fef7e0,stroke:#f9ab00,stroke-dasharray:5 3\n")
	b.WriteString("  classDef observed fill:#f1f3f4,stroke:#80868b\n")
	b.WriteString("  classDef segment fill:#e8f0fe,stroke:#1a73e8\n")

	for _, d := range t.Devices {
		label := d.Name
		if d.ManagementIP != "" && d.ManagementIP != d.Name {
			label += "<br/>" + d.ManagementIP
		}
		label += "<br/><i>" + d.Status + "</i>"
		shape := `["%s"]`
		if d.Kind == "host" {
			shape = `("%s")`
		}
		fmt.Fprintf(&b, "  %s"+shape+":::%s\n", nodeID(d.ID), mermaidText(label), d.Status)
	}
	for _, s := range t.Segments {
		fmt.Fprintf(&b, "  %s{{\"%s<br/><i>inferred segment</i>\"}}:::segment\n", segID(s.Network), s.Network)
	}
	for _, l := range t.Links {
		arrow := "==="
		if l.Status != StatusVerified {
			arrow = "-.-"
		}
		label := mermaidText(strings.Trim(fmt.Sprintf("%s ↔ %s", ShortPort(l.A.Port), ShortPort(l.B.Port)), " ↔"))
		if l.STPBlocked {
			label += " (STP blocked)"
		}
		fmt.Fprintf(&b, "  %s %s|\"%s\"| %s\n", nodeID(l.A.Device), arrow, label, nodeID(l.B.Device))
	}
	for _, s := range t.Segments {
		for _, m := range s.Members {
			fmt.Fprintf(&b, "  %s -.- %s\n", segID(s.Network), nodeID(m.Device))
		}
	}
	return b.String()
}

// DOT renders a Graphviz graph.
func DOT(t *Topology) string {
	var b strings.Builder
	b.WriteString("// Cartograph topology, generated " + t.GeneratedAt + "\n")
	b.WriteString("// solid = verified link, dashed = reported link, dotted = inferred subnet membership\n")
	b.WriteString("graph cartograph {\n")
	b.WriteString("  graph [rankdir=LR, fontname=\"Helvetica\"];\n")
	b.WriteString("  node [fontname=\"Helvetica\", fontsize=10];\n")
	b.WriteString("  edge [fontname=\"Helvetica\", fontsize=9];\n")
	colors := map[string]string{
		StatusVerified: "#1e8e3e", StatusReported: "#f9ab00", StatusObserved: "#80868b",
	}
	for _, d := range t.Devices {
		shape, style := "box", "rounded,bold"
		if d.Kind == "host" {
			shape, style = "ellipse", "solid"
		}
		if d.Status == StatusReported {
			style = "rounded,dashed"
		}
		label := d.Name
		if d.ManagementIP != "" && d.ManagementIP != d.Name {
			label += "\n" + d.ManagementIP
		}
		label += "\n(" + d.Status + ")"
		fmt.Fprintf(&b, "  %q [label=%q, shape=%s, style=%q, color=%q];\n",
			nodeID(d.ID), label, shape, style, colors[d.Status])
	}
	for _, s := range t.Segments {
		fmt.Fprintf(&b, "  %q [label=%q, shape=hexagon, color=\"#1a73e8\"];\n",
			segID(s.Network), s.Network+"\n(inferred segment)")
	}
	for _, l := range t.Links {
		style, width := "solid", "2"
		switch {
		case l.Status == StatusInferred:
			style, width = "dotted", "1"
		case l.Status != StatusVerified:
			style, width = "dashed", "1"
		}
		if l.STPBlocked {
			width = "1"
		}
		fmt.Fprintf(&b, "  %q -- %q [taillabel=%q, headlabel=%q, style=%s, penwidth=%s, tooltip=%q];\n",
			nodeID(l.A.Device), nodeID(l.B.Device), ShortPort(l.A.Port), ShortPort(l.B.Port), style, width,
			l.Status+" via "+strings.Join(l.Protocols, "+"))
	}
	for _, s := range t.Segments {
		for _, m := range s.Members {
			fmt.Fprintf(&b, "  %q -- %q [style=dotted, label=%q, color=\"#1a73e8\"];\n",
				segID(s.Network), nodeID(m.Device), m.IP)
		}
	}
	b.WriteString("}\n")
	return b.String()
}
