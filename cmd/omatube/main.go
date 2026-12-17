package main

import (
	"os"

	"github.com/allandehn/omatube/internal/omatube"
)

func main() {
	os.Exit(omatube.Main(os.Args[1:]))
}
