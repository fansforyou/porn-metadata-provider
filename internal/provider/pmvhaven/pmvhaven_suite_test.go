package pmvhaven

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestPMVHaven(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "PMVHaven Suite")
}
