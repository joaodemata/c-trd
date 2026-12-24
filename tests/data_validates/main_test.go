package data_validates_test

import (
	"os"
	"testing"

	"c_trd/tests/testutil"
)

// TestMain arranca un MongoDB temporal para las pruebas que llaman testutil.RequireMongo. Sin MongoDB esas se omiten
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithMongo(m))
}
