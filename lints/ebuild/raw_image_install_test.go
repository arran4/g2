package ebuild

import (
	"strings"
	"testing"

	"github.com/arran4/g2"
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
		{"intra-image relocation", `src_install() { mv "${ED}/usr/etc" "${ED}/etc" || die; }`, 0},
		{"intra-image brace rename", `src_install() { mv -v "${ED}"/usr/share/zsh/{vendor-completions,site-functions} || die; }`, 0},
		{"external brace sources", `src_install() { mv "${S}/foo"{,bar} "${ED}/dest/" || die; }`, 1},
		{"intra-image target directory", `src_install() { mv -t "${ED}/usr/bin" "${ED}/usr/lib/foo" || die; }`, 0},
		{"external move", `src_install() { mv "${S}"/* "${ED}" || die; }`, 1},
		{"external target directory", `src_install() { mv -t "${ED}/usr/bin" "${WORKDIR}/foo" || die; }`, 1},
		{"mixed sources", `src_install() { mv "${ED}/existing" "${S}/new" "${ED}/usr/bin" || die; }`, 1},
		{"hard link", `src_install() { ln "${ED}/usr/bin/snapctl" "${ED}/usr/lib/snapd/snapctl" || die; }`, 0},
		{"forced symbolic link", `src_install() { ln -sf html "${ED}/usr/share/doc/${PF}/en" || die; }`, 1},
		{"long symbolic link", `src_install() { ln --symbolic target "${ED}/usr/bin/link" || die; }`, 1},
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

func TestRawImageInstallDirectoryRecommendation(t *testing.T) {
	for _, v := range []struct{ source, want string }{
		{`src_install() { install -dm755 "${ED}/usr/share/assaultcube" || die; }`, "prefer dodir"},
		{`src_install() { install --directory "${ED}/usr/share/foo" || die; }`, "prefer dodir"},
		{`src_install() { install -Dm755 "${serverfile}" "${ED}/usr/lib/emacspeak/tclespeak.so" || die; }`, "prefer insinto/doins"},
	} {
		pkg := &g2.PackageData{Category: "app-misc", Name: "demo", Versions: []g2.VersionData{{Ebuild: &g2.Ebuild{Path: "demo-1.ebuild", RawText: v.source}}}}
		got := (&RawImageInstallLintRule{}).Lint("", pkg)
		if len(got) != 1 || !strings.Contains(got[0].Message, v.want) {
			t.Errorf("source %s: want %q, got %v", v.source, v.want, got)
		}
	}
}
