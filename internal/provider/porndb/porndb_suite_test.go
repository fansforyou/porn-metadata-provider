package porndb

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestPornDB(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "PornDB Suite")
}
