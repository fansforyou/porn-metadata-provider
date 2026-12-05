package onlyfans

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestOnlyFans(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "OnlyFans Suite")
}
