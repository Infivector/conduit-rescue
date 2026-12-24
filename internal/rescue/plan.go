package rescue

import "fmt"

// PlanRow is what a dry run finds for one source: the session files a count would read. It
// lists them by name and change time only and opens none.
type PlanRow struct {
	Agent string
	// ConfigDir is private and never shown.
	ConfigDir string
	Status    Status
	Files     int
}

// Plan lists, for each source, the session files a count would read, and reads none of
// their contents.
func Plan(sources []Source, opt Options) []PlanRow {
	w := newWindow(opt.Now, opt.days(), opt.Location)
	out := make([]PlanRow, 0, len(sources))
	for _, src := range sources {
		st := open(src, w)
		out = append(out, PlanRow{Agent: src.Reader.Agent, ConfigDir: src.ConfigDir, Status: st.ev.Status, Files: len(st.files)})
	}
	return out
}

// RenderDryRun renders a dry run: how many files would be read for each agent.
func RenderDryRun(rows []PlanRow, days int, o Render) []byte {
	var public []PlanRow
	for _, r := range rows {
		if o.covered(r.Agent) {
			public = append(public, r)
		}
	}
	rows = public
	s := &screen{o: o}
	agents := make([]AgentReport, len(rows))
	for i, r := range rows {
		agents[i] = AgentReport{Agent: r.Agent, Status: r.Status}
	}
	names := o.sourceNames(agents)
	s.raw(s.bold(fmt.Sprintf(textDryHead, days)))
	s.blank()
	var cells [][]string
	for i, r := range rows {
		cell := countOf(r.Files, "session file", "session files")
		switch r.Status {
		case StatusCounted:
		case StatusConfigMissing:
			cell = reasonMissing
		case StatusConfigUnreadable:
			cell = reasonUnreadable
		default:
			cell = reasonNoWording
		}
		cells = append(cells, []string{names[i], cell})
	}
	for _, l := range layout(cells, func(int) bool { return false }, "   ") {
		s.raw(l)
	}
	s.blank()
	s.say("", textDryTail)
	return s.bytes()
}
