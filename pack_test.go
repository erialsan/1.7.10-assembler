package main

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSelectRuntimeJar(t *testing.T) {
	cases := []struct {
		name   string
		glob   string
		assets []string
		want   string
	}{
		{
			name: "lwjgl3ify",
			assets: []string{
				"lwjgl3ify-3.1.3-api.jar",
				"lwjgl3ify-3.1.3-curse.zip",
				"lwjgl3ify-3.1.3-dev-preshadow.jar",
				"lwjgl3ify-3.1.3-dev.jar",
				"lwjgl3ify-3.1.3-forgePatches.jar",
				"lwjgl3ify-3.1.3-multimc.zip",
				"lwjgl3ify-3.1.3-sources.jar",
				"lwjgl3ify-3.1.3.jar",
				"version.json",
			},
			want: "lwjgl3ify-3.1.3.jar",
		},
		{
			name: "angelica",
			assets: []string{
				"angelica-2.2.61-api-predowngrade.jar",
				"angelica-2.2.61-api.jar",
				"angelica-2.2.61-dev-preshadow.jar",
				"angelica-2.2.61-dev.jar",
				"angelica-2.2.61-predowngrade.jar",
				"angelica-2.2.61-sources.jar",
				"angelica-2.2.61.jar",
			},
			want: "angelica-2.2.61.jar",
		},
		{
			name: "coretweaks-gtnh",
			assets: []string{
				"coretweaks-0.3.7-GTNH-api.jar",
				"coretweaks-0.3.7-GTNH-dev-preshadow.jar",
				"coretweaks-0.3.7-GTNH-dev.jar",
				"coretweaks-0.3.7-GTNH-sources.jar",
				"coretweaks-0.3.7-GTNH.jar",
			},
			want: "coretweaks-0.3.7-GTNH.jar",
		},
		{
			name: "coretweaks-nomixin-excluded",
			assets: []string{
				"CoreTweaks-1.7.10-0.3.3.2+nomixin.jar",
				"CoreTweaks-1.7.10-0.3.3.2.jar",
			},
			want: "CoreTweaks-1.7.10-0.3.3.2.jar",
		},
		{
			name: "notenoughitems",
			assets: []string{
				"NotEnoughItems-2.9.38-GTNH-dev-preshadow.jar",
				"NotEnoughItems-2.9.38-GTNH-dev.jar",
				"NotEnoughItems-2.9.38-GTNH-sources.jar",
				"NotEnoughItems-2.9.38-GTNH.jar",
			},
			want: "NotEnoughItems-2.9.38-GTNH.jar",
		},
		{
			name: "codechickencore",
			assets: []string{
				"CodeChickenCore-1.5.3-dev.jar",
				"CodeChickenCore-1.5.3-sources.jar",
				"CodeChickenCore-1.5.3.jar",
			},
			want: "CodeChickenCore-1.5.3.jar",
		},
		{
			name: "unimixins",
			glob: "+unimixins-all-1.7.10-*.jar",
			assets: []string{
				"+unimixins-all-1.7.10-0.3.2-dev.jar",
				"+unimixins-all-1.7.10-0.3.2.jar",
				"+unimixins-compat-1.7.10-0.3.2.jar",
				"+unimixins-gtnhmixins-1.7.10-0.3.2+2.2.0.jar",
			},
			want: "+unimixins-all-1.7.10-0.3.2.jar",
		},
		{
			name: "falsepatternlib",
			assets: []string{
				"falsepatternlib-mc1.7.10-1.12.2-api.jar",
				"falsepatternlib-mc1.7.10-1.12.2-deploader.jar",
				"falsepatternlib-mc1.7.10-1.12.2-deploader_stub.jar",
				"falsepatternlib-mc1.7.10-1.12.2-dev.jar",
				"falsepatternlib-mc1.7.10-1.12.2-sources.jar",
				"falsepatternlib-mc1.7.10-1.12.2.jar",
			},
			want: "falsepatternlib-mc1.7.10-1.12.2.jar",
		},
		{
			name: "chunkapi",
			assets: []string{
				"chunkapi-mc1.7.10-0.8.4-api.jar",
				"chunkapi-mc1.7.10-0.8.4-dev-prestub.jar",
				"chunkapi-mc1.7.10-0.8.4-dev.jar",
				"chunkapi-mc1.7.10-0.8.4-sources.jar",
				"chunkapi-mc1.7.10-0.8.4.jar",
			},
			want: "chunkapi-mc1.7.10-0.8.4.jar",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var list []ReleaseAsset
			for _, a := range tc.assets {
				list = append(list, ReleaseAsset{Name: a, DownloadURL: "https://example.invalid/" + a})
			}
			got, err := selectRuntimeJar(list, tc.glob)
			if err != nil {
				t.Fatalf("selectRuntimeJar() error = %v", err)
			}
			if got.Name != tc.want {
				t.Fatalf("got %q, want %q", got.Name, tc.want)
			}
		})
	}
}

func TestBuildZipsAndOverrides(t *testing.T) {
	tmp := t.TempDir()

	cursePatch := filepath.Join(tmp, "lwjgl3ify-3.1.3-curse.zip")
	writeTestZip(t, cursePatch, map[string]string{
		"manifest-additions.json":              `{"minecraft":{"javaVersion":25,"patches":["patches/org.lwjgl3.json"]}}`,
		"overrides/patches/org.lwjgl3.json":    `{"uid":"org.lwjgl3"}`,
		"overrides/libraries/forgePatches.jar": "patches-bytes",
	})

	multimcPatch := filepath.Join(tmp, "lwjgl3ify-3.1.3-multimc.zip")
	writeTestZip(t, multimcPatch, map[string]string{
		"mmc-pack.json":           `{"formatVersion":1,"components":[]}`,
		"patches/org.lwjgl3.json": `{"uid":"org.lwjgl3"}`,
		"libraries/forge.jar":     "forge-bytes",
	})

	modJar := filepath.Join(tmp, "angelica-2.2.61.jar")
	if err := os.WriteFile(modJar, []byte("jar-data"), 0o644); err != nil {
		t.Fatal(err)
	}

	overridesDir := filepath.Join(tmp, "overrides")
	if err := os.MkdirAll(filepath.Join(overridesDir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(overridesDir, "config", "test.cfg"), []byte("ok=true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := PackConfig{Name: "Optimized 1.7.10", Author: "erialsan", RecommendedRAM: 4096}
	mods := []localFile{{name: "angelica-2.2.61.jar", path: modJar}}

	curseOut := filepath.Join(tmp, "curseforge.zip")
	if err := buildCurseForgeZip(curseOut, cfg, "2026.12.26", cursePatch, mods, overridesDir); err != nil {
		t.Fatalf("buildCurseForgeZip() error = %v", err)
	}
	curseEntries := readZipEntries(t, curseOut)
	for _, want := range []string{
		"manifest.json",
		"overrides/patches/org.lwjgl3.json",
		"overrides/libraries/forgePatches.jar",
		"overrides/mods/angelica-2.2.61.jar",
		"overrides/config/test.cfg",
	} {
		if _, ok := curseEntries[want]; !ok {
			t.Errorf("curseforge.zip missing %q", want)
		}
	}
	var mf map[string]any
	if err := json.Unmarshal([]byte(curseEntries["manifest.json"]), &mf); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if mf["name"] != "Optimized 1.7.10" || mf["version"] != "2026.12.26" {
		t.Errorf("unexpected manifest header: %v", mf)
	}
	mc := mf["minecraft"].(map[string]any)
	if mc["javaVersion"] != float64(25) {
		t.Errorf("javaVersion = %v, want 25", mc["javaVersion"])
	}

	multimcOut := filepath.Join(tmp, "multimc.zip")
	if err := buildMultiMCZip(multimcOut, cfg, "2026.12.26", multimcPatch, mods, overridesDir); err != nil {
		t.Fatalf("buildMultiMCZip() error = %v", err)
	}
	mmcEntries := readZipEntries(t, multimcOut)
	for _, want := range []string{
		"Optimized 1.7.10/mmc-pack.json",
		"Optimized 1.7.10/patches/org.lwjgl3.json",
		"Optimized 1.7.10/libraries/forge.jar",
		"Optimized 1.7.10/instance.cfg",
		"Optimized 1.7.10/.minecraft/mods/angelica-2.2.61.jar",
		"Optimized 1.7.10/.minecraft/config/test.cfg",
	} {
		if _, ok := mmcEntries[want]; !ok {
			t.Errorf("multimc.zip missing %q", want)
		}
	}
	if !strings.Contains(mmcEntries["Optimized 1.7.10/instance.cfg"], "OverrideJavaArgs=false") {
		t.Errorf("instance.cfg should keep OverrideJavaArgs=false")
	}
}

func TestValidateZipRelPathRejectsTraversal(t *testing.T) {
	for _, bad := range []string{"", "../evil", "a/../b", "/abs/path", `win\path`, "C:drive"} {
		if _, err := validateZipRelPath(bad); err == nil {
			t.Errorf("validateZipRelPath(%q) succeeded, want error", bad)
		}
	}
}

func TestDiffManifests(t *testing.T) {
	base := &BuildManifest{
		Name:          "Optimized 1.7.10",
		ConfigHash:    "aaa",
		OverridesHash: "bbb",
		Mods: []ResolvedMod{
			{Repo: "GTNewHorizons/Angelica", Tag: "2.2.60", Jar: ResolvedAsset{Name: "angelica-2.2.60.jar"}},
		},
	}

	if changed, _ := diffManifests(base, base); changed {
		t.Fatal("expected no change for identical manifests")
	}

	next := &BuildManifest{
		Name:          "Optimized 1.7.10",
		Version:       "2026.12.26",
		ConfigHash:    "aaa",
		OverridesHash: "bbb",
		Mods: []ResolvedMod{
			{Repo: "GTNewHorizons/Angelica", Tag: "2.2.61", Jar: ResolvedAsset{Name: "angelica-2.2.61.jar"}},
		},
	}
	changed, notes := diffManifests(base, next)
	if !changed {
		t.Fatal("expected change when mod tag updates")
	}
	if !strings.Contains(notes, "`2.2.60` -> `2.2.61`") {
		t.Fatalf("notes missing version diff:\n%s", notes)
	}
}

func writeTestZip(t *testing.T, dest string, files map[string]string) {
	t.Helper()
	f, err := os.Create(dest)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func readZipEntries(t *testing.T, zipPath string) map[string]string {
	t.Helper()
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()

	out := make(map[string]string, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, rerr := rc.Read(buf)
			if n > 0 {
				b.Write(buf[:n])
			}
			if rerr != nil {
				break
			}
		}
		_ = rc.Close()
		out[f.Name] = b.String()
	}
	return out
}
