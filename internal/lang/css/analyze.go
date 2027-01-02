package css

import (
	"github.com/liu-zhengdong/catscoop/internal/lang"
)

// Analyze extracts structural size, duplication fingerprint, and debt markers
// for CSS stylesheets without requiring an external parser dependency.
// Stylesheets stay declarative (zero branches/functions/import edges) so they
// enforce file-size and duplication ratchets without diluting code branch or
// test density ratios.
func Analyze(relPath string, src []byte, isTest bool) lang.FileIR {
	return lang.InitFileIR(relPath, "css", lang.SrcAnchorModule(relPath), src, isTest)
}
