package testids

func init() {
	IDs = append(IDs,
		// Decisions index (/p/<project>/decisions). Rows are keyed by the
		// recording issue's slug and the decision id ("d-1").
		"decisions.empty",
		// wb/bars' fold of the rows past the first (bars.<key>.more).
		"bars.*.more",
		"decisions.row.*.*.date",
		"decisions.nomatch",
		"decisions.toast",
		"decisions.nomatch.clear",
		"decisions.row.*.*",
		"decisions.row.*.*.copy",
		"decisions.row.*.*.text",
		"decisions.row.*.*.cited",
		"decisions.row.*.*.state",

		// Decisions log (Workshop Board L2, templates/decisions_wb.html and
		// _workshop_decisions.html).
		"decisions.count",
		"decisions.log",
		"decisions.day",
		"decisions.fold.*",
		"decisions.open_all",
		"decisions.thread.*",
		"decisions.row.*.*.quote",
		"decisions.row.*.*.confirm",
		"decisions.row.*.*.words",
		"decisions.row.*.*.question",
		"decisions.row.*.*.yolo",
		"decisions.row.*.*.hard",
		"decisions.row.*.*.scope",
		"decisions.row.*.*.hard_box",
		"decisions.row.*.*.make_hard",
		"decisions.hygiene",
		"decisions.start_ceo",
	)
}
