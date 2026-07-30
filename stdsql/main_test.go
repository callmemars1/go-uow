package stdsql_test

import (
	"os"
	"testing"

	"github.com/callmemars1/go-uow/v2/internal/testsupport"
)

func TestMain(m *testing.M) {
	os.Exit(testsupport.Main(m))
}
