package gollmiver

import "testing"

// Quirks must exist before a spec can name them.
func init() {
	noop := func(*Request, ModelSpec) []Adjustment { return nil }
	RegisterQuirk(Quirk{Name: "ptest-x", Before: noop})
	RegisterQuirk(Quirk{Name: "ptest-y", Before: noop})
}

// matrixFor parses a test matrix. Tests use their own driver names so they
// do not depend on any real driver's defaults.
func matrixFor(t *testing.T, src string) *Matrix {
	t.Helper()
	m, err := ParseMatrix([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func profile(t *testing.T, driver, model string, m *Matrix) string {
	t.Helper()
	p, err := Profile(driver, model, m)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Rule 3: the same call twice gives the same answer.
func TestProfileIsDeterministic(t *testing.T) {
	m := matrixFor(t, `
[ptest."a*"]
reasoning_efforts = ["low", "high"]
quirks = ["ptest-x", "ptest-y"]
`)
	first := profile(t, "ptest", "a1", m)
	for range 20 {
		if got := profile(t, "ptest", "a1", m); got != first {
			t.Fatalf("profile changed between calls: %q then %q", first, got)
		}
	}
}

// Rule 1: changing one row moves Profile for the models that row matches
// and for no other model.
func TestProfileFollowsMatrixRows(t *testing.T) {
	before := matrixFor(t, `
[ptest."a*"]
max_output_tokens = 100
[ptest."b*"]
max_output_tokens = 100
`)
	after := matrixFor(t, `
[ptest."a*"]
max_output_tokens = 200
[ptest."b*"]
max_output_tokens = 100
`)
	if profile(t, "ptest", "a1", before) == profile(t, "ptest", "a1", after) {
		t.Error("a1 matches the edited row, but its profile did not change")
	}
	if profile(t, "ptest", "b1", before) != profile(t, "ptest", "b1", after) {
		t.Error("b1 does not match the edited row, but its profile changed")
	}
}

// Rule 2: bumping a driver's encoder version moves every model of that
// driver, and no model of another driver.
func TestProfileFollowsEncoderVersion(t *testing.T) {
	m := matrixFor(t, `
[ptest."*"]
vision = true
[qtest."*"]
vision = true
`)
	pBefore := profile(t, "ptest", "a1", m)
	p2Before := profile(t, "ptest", "b1", m)
	qBefore := profile(t, "qtest", "a1", m)

	old, had := encoderVersions["ptest"]
	encoderVersions["ptest"] = 2
	t.Cleanup(func() {
		if had {
			encoderVersions["ptest"] = old
		} else {
			delete(encoderVersions, "ptest")
		}
	})

	if profile(t, "ptest", "a1", m) == pBefore || profile(t, "ptest", "b1", m) == p2Before {
		t.Error("bumping ptest did not change every ptest model")
	}
	if profile(t, "qtest", "a1", m) != qBefore {
		t.Error("bumping ptest changed a qtest model")
	}
}

// "Unset" must not look like zero.
func TestProfileUnsetTemperatureIsNotZero(t *testing.T) {
	unset := matrixFor(t, `[ptest."*"]`+"\nvision = true")
	zero := matrixFor(t, `[ptest."*"]`+"\nfixed_temperature = 0")
	if profile(t, "ptest", "a", unset) == profile(t, "ptest", "a", zero) {
		t.Error("an unset fixed temperature and 0 gave the same profile")
	}
}

// Efforts are a set (order is free); quirks are a sequence (order counts).
func TestProfileListOrder(t *testing.T) {
	efforts1 := matrixFor(t, `[ptest."*"]`+"\nreasoning_efforts = [\"low\", \"high\"]")
	efforts2 := matrixFor(t, `[ptest."*"]`+"\nreasoning_efforts = [\"high\", \"low\"]")
	if profile(t, "ptest", "a", efforts1) != profile(t, "ptest", "a", efforts2) {
		t.Error("reordering reasoning_efforts changed the profile")
	}

	quirks1 := matrixFor(t, `[ptest."*"]`+"\nquirks = [\"ptest-x\", \"ptest-y\"]")
	quirks2 := matrixFor(t, `[ptest."*"]`+"\nquirks = [\"ptest-y\", \"ptest-x\"]")
	if profile(t, "ptest", "a", quirks1) == profile(t, "ptest", "a", quirks2) {
		t.Error("reordering quirks did not change the profile")
	}
}
