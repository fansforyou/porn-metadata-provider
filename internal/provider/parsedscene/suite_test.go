package parsedscene

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestParsedScene(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "ParsedScene Suite")
}
