package agents

import (
	"fmt"
	"strings"
)

// The scripted agents carry one canned script per seeded project. The script
// is picked from the agent's own context (the frozen v0 baseline the app
// passes in, else the permission-filtered snapshot), never from global state.
const projectAcme = "acme"

// projectOf recognises the project an agent runs in. The baseline is the
// most reliable signal (it is not permission filtered and is always passed by
// the app); without one the snapshot's own keys are used. Anything else is
// an unknown project and gets the generic, proposal-free fallback.
func projectOf(c Context) string {
	if in := c.Req.Baseline; in != nil {
		if in.ProjectID == "prj_acme" || strings.Contains(in.Brief, "Acme Runners") {
			return projectAcme
		}
		return ""
	}
	s := c.Snapshot
	if s == nil {
		return ""
	}
	if s.IntentByKey("social.post.create") != nil || s.BranchByKey("social") != nil {
		return projectAcme
	}
	return ""
}

// unscripted is the safe answer for a project without a demo script: no
// ops, one ambiguity, nothing borrowed from another project.
func unscripted(agent string, c Context) Proposal {
	amb := "This project has no demo script, so I propose nothing. " +
		"A real deployment would call Claude with the same permission-filtered context and return typed proposals for review."
	return Proposal{
		Rationale:   "No demo script for this project.",
		Ambiguities: []string{amb},
		Lines: []string{
			fmt.Sprintf("Running as %s (agent %s): read %d entities visible to you.", c.Req.UserName, agent, len(c.InputRefs)),
			"No change proposed.",
			amb,
		},
	}
}
