// Command node-dist-manifest writes <dir>/manifest.json for a directory of
// cross-built agent-groups-<platform> binaries. It is invoked by
// scripts/build-node-dist.sh so hashes, sizes and the compat range
// (internal/version) have one source of truth.
package main

import (
	"flag"
	"fmt"
	"os"

	"agent-groups/internal/nodedist"
)

func main() {
	dir := flag.String("dir", "", "directory containing agent-groups-<platform> binaries")
	ver := flag.String("version", "", "build version label (e.g. v0.2.0-alpha.3)")
	flag.Parse()
	if *dir == "" || *ver == "" {
		fmt.Fprintln(os.Stderr, "usage: node-dist-manifest -dir <dir> -version <label>")
		os.Exit(2)
	}
	m, err := nodedist.WriteManifest(*dir, *ver)
	if err != nil {
		fmt.Fprintln(os.Stderr, "node-dist-manifest:", err)
		os.Exit(1)
	}
	fmt.Printf("wrote %s/%s (version=%s platforms=%d compat=>=%s <%s)\n",
		*dir, nodedist.ManifestFile, m.Version, len(m.Platforms), m.Compat.Min, m.Compat.Max)
}
