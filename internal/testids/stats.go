package testids

func init() {
	IDs = append(IDs,
		// Stats ids the Workshop page (stats_wb.html) kept.
		"stats.chart.*",
		"stats.card.*",
		"stats.snapshots",
		"stats.updating",
		"stats.done",
		"stats.table.*",
		"stats.drilldown",
		"stats.backfill_hint",
		"stats.tables",
		"stats.overview",
		"stats.overview.row",
		"stats.overview.privacy",
		"stats.overview.privacy.*",
		"stats.overview.none",
		"stats.time",

		// The hall's Stats page and /stats on the Workshop Board
		// (stats_wb.html, stats_overview_wb.html, _workshop_stats.html).
		"stats.page",
		"stats.now",
		"stats.gauge.*",
		"stats.trends",
		"stats.locked",
		"stats.see_also.*",
		"stats.cost",
		"stats.cli",
		"stats.table_card.*",
		"stats.fold.*",
		"stats.empty",
		// The page head and the time rules.
		"stats.all",
		"stats.saved",
		"stats.time_rules",
		"stats.overview.ratio",
		// The Decisions card (wb/decisions-card, stats_decisions.go).
		"stats.decisions",
		"stats.decisions.card",
		"stats.decisions.error",
		"stats.decisions.sub",
		"stats.decisions.*",
		"stats.decisions.scopes",
		"stats.decisions.scope.*",
		// The Spec flow section (stats_specflow.go); its cards are
		// stats.table_card.specflow-*.
		"stats.specflow",
		"stats.specflow.err",
	)
}
