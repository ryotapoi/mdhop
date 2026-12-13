package main

import (
	"fmt"
	"io"

	"github.com/ryotapoi/mdhop/internal/core"
)

type mentionsJSONOutput struct {
	Entry    jsonNodeInfo                     `json:"entry"`
	Incoming selection[jsonList[jsonMention]] `json:"incoming,omitzero"`
	Outgoing selection[jsonList[jsonMention]] `json:"outgoing,omitzero"`
	Total    jsonMentionsTotal                `json:"total"`
}

type jsonMention struct {
	jsonNodeInfo
	MatchedText string           `json:"matched_text"`
	Location    jsonLinkLocation `json:"location"`
	Excerpt     string           `json:"excerpt"`
}

type jsonMentionsTotal struct {
	Incoming optional[int] `json:"incoming,omitzero"`
	Outgoing optional[int] `json:"outgoing,omitzero"`
}

func toJSONMentions(mentions []core.Mention) jsonList[jsonMention] {
	items := make([]jsonMention, len(mentions))
	for i, m := range mentions {
		items[i] = jsonMention{
			jsonNodeInfo: toJSONNodeInfo(m.NodeInfo),
			MatchedText:  m.MatchedText,
			Location:     toJSONLinkLocation(m.Location),
			Excerpt:      m.Excerpt,
		}
	}
	return jsonArray(items)
}

func printMentionsJSON(w io.Writer, r *core.MentionsResult) error {
	out := mentionsJSONOutput{
		Entry: toJSONNodeInfo(r.Entry),
		Total: jsonMentionsTotal{Incoming: optionalPointer(r.Total.Incoming), Outgoing: optionalPointer(r.Total.Outgoing)},
	}
	out.Incoming = mapSelection(r.Incoming, toJSONMentions)
	out.Outgoing = mapSelection(r.Outgoing, toJSONMentions)
	return encodeJSON(w, out)
}

func printMentionsText(w *textErrorWriter, r *core.MentionsResult) error {
	fmt.Fprintln(w, "entry:")
	writeQueryNodeText(w, r.Entry, "  ")
	if r.Incoming.IsSelected() {
		writeMentionsText(w, "incoming", r.Incoming.Value())
	}
	if r.Outgoing.IsSelected() {
		writeMentionsText(w, "outgoing", r.Outgoing.Value())
	}
	fmt.Fprintln(w, "total:")
	if r.Total.Incoming != nil {
		fmt.Fprintf(w, "  incoming: %d\n", *r.Total.Incoming)
	}
	if r.Total.Outgoing != nil {
		fmt.Fprintf(w, "  outgoing: %d\n", *r.Total.Outgoing)
	}
	return w.err
}

func writeMentionsText(w *textErrorWriter, label string, mentions []core.Mention) {
	fmt.Fprintf(w, "%s:\n", label)
	if len(mentions) == 0 {
		fmt.Fprintln(w, "  （該当なし）")
	}
	for _, m := range mentions {
		writeQueryNodeText(w, m.NodeInfo, "  ")
		matched := quoteJSONText(m.MatchedText)
		excerpt := quoteJSONText(m.Excerpt)
		fmt.Fprintf(w, "    matched_text: %s\n    location: %s\n    excerpt: %s\n", matched, formatLinkLocationText(m.Location), excerpt)
	}
}
