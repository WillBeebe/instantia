package research

import "github.com/WillBeebe/instantia/research/internal/policy"

// CheckNectereAggregate evaluates the Fari 4 contract for dag-ctl aggregate output.
func CheckNectereAggregate(status, ratio string) bool {
	ok, err := policy.NectereAggregateOk(status == "ok", ratio == "1/2")
	return err == nil && ok
}

// CheckNectereRecheck evaluates the Fari 4 contract for dag-ctl recheck --plan output.
func CheckNectereRecheck(status string, items [][2]string) bool {
	itemsOK := len(items) == 2 &&
		items[0][0] == "failure-rate" && items[0][1] == "planned" &&
		items[1][0] == "release" && items[1][1] == "planned"
	ok, err := policy.NectereRecheckOk(status == "ok", itemsOK)
	return err == nil && ok
}
