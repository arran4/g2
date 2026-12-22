package ebuild

import (
	"github.com/arran4/g2"
	"testing"
)

func TestRawImageInstall(t *testing.T) {
	for _, v := range []struct {
		name, source string
		want         int
	}{
		{"flutter", `src_install() {
 mkdir "${ED}/opt"
 mv "${S}" "${ED}/opt/flutter"
 chmod -R u+w "${ED}/opt/flutter/bin/cache"
 }`, 3},
		{"native", `src_install() { dodir /opt; insinto /opt; doins -r flutter; fperms u+w /opt/flutter; }`, 0},
		{"build tree", `src_prepare() { mkdir "${S}/build"; mv a "${S}/b"; chmod -R u+w "${S}"; }
 src_install() { mkdir "${WORKDIR}/out"; emake DESTDIR="${D}" install; }`, 0},
		{"strings", `src_install() {
 # mkdir "${ED}/opt"
 echo 'mkdir "${ED}/opt"'
 echo "mkdir ${ED}/opt"
 cp "${ED}/source" "${T}/backup"
 mkdir "${EDITION}/opt"
 mkdir "\$ED/opt"
 }`, 0},
		{"helper", `install_more() { install -m 755 x "${D}/usr/bin/x"; }
 src_install() { install_more; }`, 1},
		{"preinst", `pkg_preinst() { chmod 755 "${ED}/foo"; }`, 0},
		{"substitution", `src_install() { echo "$(mkdir "${ED}/foo")"; }`, 0},
		{"links", `src_install() { ln -s ../foo "${ED}/usr/bin/foo"; cp -t "${ED}/usr/share" foo; }`, 2},
	} {
		t.Run(v.name, func(t *testing.T) {
			pkg := &g2.PackageData{Category: "app-misc", Name: "demo", Versions: []g2.VersionData{{Ebuild: &g2.Ebuild{Path: "demo-1.ebuild", RawText: v.source}}}}
			got := (&RawImageInstallLintRule{}).Lint("", pkg)
			if len(got) != v.want {
				t.Fatalf("got %d diagnostics, want %d: %v", len(got), v.want, got)
			}
		})
	}
}
