// Command namedshard runs the namedshard analyzer; see that package.
package main

import (
	"golang.org/x/tools/go/analysis/singlechecker"

	"backend/internal/namedshard"
)

func main() { singlechecker.Main(namedshard.Analyzer) }
