package app

import "ferry/internal/safefetch"

func normalizeSavedProbeURLs(state *savedSession) {
	owners := make(map[string]*savedSubscription)
	for i := range state.Subs {
		for _, id := range state.Subs[i].GroupIDs {
			owners[id] = &state.Subs[i]
		}
	}
	for i := range state.Config.Groups {
		g := &state.Config.Groups[i]
		if sub := owners[g.ID]; sub != nil {
			if safefetch.NormalizeImportedProbe(&g.TestURL) {
				sub.View.Warnings = mergeSubWarnings(sub.View.Warnings, []string{safefetch.ProbeReplacementWarning})
			}
		} else if g.TestURL != "" && !safefetch.ValidProbeURL(g.TestURL) {
			g.TestURL = safefetch.DefaultProbeURL
		}
	}
}
