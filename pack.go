package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	defaultPackName  = "Optimized 1.7.10"
	defaultAuthor    = "erialsan"
	defaultRAMMB     = 4096
	defaultMCVersion = "1.7.10"
	defaultForgeID   = "forge-10.13.4.1614"
)

type ModSpec struct {
	Repo  string `json:"repo"`
	Tag   string `json:"tag,omitempty"`
	Asset string `json:"asset,omitempty"`
}

type PackConfig struct {
	Name           string    `json:"name"`
	Author         string    `json:"author"`
	RecommendedRAM int       `json:"recommendedRam"`
	Lwjgl3ify      ModSpec   `json:"lwjgl3ify"`
	Mods           []ModSpec `json:"mods"`
}

type ResolvedAsset struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256,omitempty"`
}

type ResolvedMod struct {
	Repo       string         `json:"repo"`
	Tag        string         `json:"tag"`
	Jar        ResolvedAsset  `json:"jar"`
	CurseZip   *ResolvedAsset `json:"curseZip,omitempty"`
	MultiMCZip *ResolvedAsset `json:"multimcZip,omitempty"`
}

type BuildManifest struct {
	Name          string        `json:"name"`
	Version       string        `json:"version,omitempty"`
	GeneratedAt   string        `json:"generatedAt,omitempty"`
	ConfigHash    string        `json:"configHash"`
	OverridesHash string        `json:"overridesHash"`
	Mods          []ResolvedMod `json:"mods"`
}

type localFile struct {
	name string
	path string
}

type zipEntry struct {
	data     []byte
	diskPath string
	zipSrc   *zip.File
	modTime  time.Time
}

func loadPackConfig(packPath string) (PackConfig, string, error) {
	raw, err := os.ReadFile(packPath)
	if err != nil {
		return PackConfig{}, "", fmt.Errorf("read %s: %w", packPath, err)
	}
	var cfg PackConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return PackConfig{}, "", fmt.Errorf("parse %s: %w", packPath, err)
	}
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = defaultPackName
	}
	if strings.TrimSpace(cfg.Author) == "" {
		cfg.Author = defaultAuthor
	}
	if cfg.RecommendedRAM <= 0 {
		cfg.RecommendedRAM = defaultRAMMB
	}
	if strings.TrimSpace(cfg.Lwjgl3ify.Repo) == "" {
		return PackConfig{}, "", fmt.Errorf("%s: lwjgl3ify.repo is required", packPath)
	}
	sum := sha256.Sum256(raw)
	return cfg, hex.EncodeToString(sum[:]), nil
}

func loadBuildManifest(manifestPath string) (*BuildManifest, error) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}
	var m BuildManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", manifestPath, err)
	}
	return &m, nil
}

func hashDirectory(dir string) (string, error) {
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}

	var files []string
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil {
			return relErr
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", nil
	}
	sort.Strings(files)

	h := sha256.New()
	for _, rel := range files {
		_, _ = io.WriteString(h, rel+"\x00")
		f, openErr := os.Open(filepath.Join(dir, filepath.FromSlash(rel)))
		if openErr != nil {
			return "", openErr
		}
		_, copyErr := io.Copy(h, f)
		_ = f.Close()
		if copyErr != nil {
			return "", copyErr
		}
		_, _ = io.WriteString(h, "\x00")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func resolvePack(ctx context.Context, gh *GitHubClient, cfg PackConfig, configHash, overridesDir string) (*BuildManifest, error) {
	overridesHash, err := hashDirectory(overridesDir)
	if err != nil {
		return nil, fmt.Errorf("hash overrides %s: %w", overridesDir, err)
	}

	lwjglRel, err := gh.FetchRelease(ctx, cfg.Lwjgl3ify.Repo, cfg.Lwjgl3ify.Tag)
	if err != nil {
		return nil, err
	}
	lwjglJar, err := selectRuntimeJar(lwjglRel.Assets, cfg.Lwjgl3ify.Asset)
	if err != nil {
		return nil, fmt.Errorf("%s@%s jar: %w", cfg.Lwjgl3ify.Repo, lwjglRel.TagName, err)
	}
	curseZip, err := selectAssetGlob(lwjglRel.Assets, "lwjgl3ify-*-curse.zip")
	if err != nil {
		return nil, fmt.Errorf("%s@%s curse zip: %w", cfg.Lwjgl3ify.Repo, lwjglRel.TagName, err)
	}
	multimcZip, err := selectAssetGlob(lwjglRel.Assets, "lwjgl3ify-*-multimc.zip")
	if err != nil {
		return nil, fmt.Errorf("%s@%s multimc zip: %w", cfg.Lwjgl3ify.Repo, lwjglRel.TagName, err)
	}

	mods := make([]ResolvedMod, 0, 1+len(cfg.Mods))
	mods = append(mods, ResolvedMod{
		Repo:       cfg.Lwjgl3ify.Repo,
		Tag:        lwjglRel.TagName,
		Jar:        ResolvedAsset{Name: lwjglJar.Name, URL: lwjglJar.DownloadURL},
		CurseZip:   &ResolvedAsset{Name: curseZip.Name, URL: curseZip.DownloadURL},
		MultiMCZip: &ResolvedAsset{Name: multimcZip.Name, URL: multimcZip.DownloadURL},
	})

	for _, spec := range cfg.Mods {
		rel, err := gh.FetchRelease(ctx, spec.Repo, spec.Tag)
		if err != nil {
			return nil, err
		}
		jar, err := selectRuntimeJar(rel.Assets, spec.Asset)
		if err != nil {
			return nil, fmt.Errorf("%s@%s: %w", spec.Repo, rel.TagName, err)
		}
		mods = append(mods, ResolvedMod{
			Repo: spec.Repo,
			Tag:  rel.TagName,
			Jar:  ResolvedAsset{Name: jar.Name, URL: jar.DownloadURL},
		})
	}

	return &BuildManifest{
		Name:          cfg.Name,
		ConfigHash:    configHash,
		OverridesHash: overridesHash,
		Mods:          mods,
	}, nil
}

func diffManifests(prev, curr *BuildManifest) (bool, string) {
	var changes []string
	if prev == nil {
		changes = append(changes, "Initial release")
	} else {
		if prev.ConfigHash != curr.ConfigHash {
			changes = append(changes, "Updated `pack.json`")
		}
		if prev.OverridesHash != curr.OverridesHash {
			changes = append(changes, "Updated `overrides/`")
		}

		prevByRepo := make(map[string]ResolvedMod, len(prev.Mods))
		for _, m := range prev.Mods {
			prevByRepo[m.Repo] = m
		}
		currByRepo := make(map[string]ResolvedMod, len(curr.Mods))
		for _, m := range curr.Mods {
			currByRepo[m.Repo] = m
			old, ok := prevByRepo[m.Repo]
			if !ok {
				changes = append(changes, fmt.Sprintf("Added `%s` (`%s`)", m.Repo, m.Tag))
				continue
			}
			if old.Tag != m.Tag {
				changes = append(changes, fmt.Sprintf("Updated `%s`: `%s` -> `%s`", m.Repo, old.Tag, m.Tag))
			} else if !sameResolvedAssets(old, m) {
				changes = append(changes, fmt.Sprintf("Changed assets for `%s` (`%s`)", m.Repo, m.Tag))
			}
		}
		for _, old := range prev.Mods {
			if _, ok := currByRepo[old.Repo]; !ok {
				changes = append(changes, fmt.Sprintf("Removed `%s` (`%s`)", old.Repo, old.Tag))
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "## %s", curr.Name)
	if curr.Version != "" {
		fmt.Fprintf(&b, " %s", curr.Version)
	}
	b.WriteString("\n\n")

	if len(changes) > 0 {
		b.WriteString("### Changes\n\n")
		for _, c := range changes {
			fmt.Fprintf(&b, "- %s\n", c)
		}
		b.WriteString("\n")
	}

	b.WriteString("### Included Mods\n\n")
	hasSHA := len(curr.Mods) > 0 && curr.Mods[0].Jar.SHA256 != ""
	if hasSHA {
		b.WriteString("| Repository | Version | File | SHA256 |\n")
		b.WriteString("| --- | --- | --- | --- |\n")
		for _, m := range curr.Mods {
			fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | `%s` |\n", m.Repo, m.Tag, m.Jar.Name, shortHash(m.Jar.SHA256))
		}
	} else {
		b.WriteString("| Repository | Version | File |\n")
		b.WriteString("| --- | --- | --- |\n")
		for _, m := range curr.Mods {
			fmt.Fprintf(&b, "| `%s` | `%s` | `%s` |\n", m.Repo, m.Tag, m.Jar.Name)
		}
	}

	return len(changes) > 0, b.String()
}

func sameResolvedAssets(a, b ResolvedMod) bool {
	if a.Jar.Name != b.Jar.Name {
		return false
	}
	return assetName(a.CurseZip) == assetName(b.CurseZip) && assetName(a.MultiMCZip) == assetName(b.MultiMCZip)
}

func assetName(a *ResolvedAsset) string {
	if a == nil {
		return ""
	}
	return a.Name
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

func validateZipRelPath(raw string) (string, error) {
	if raw == "" || strings.ContainsAny(raw, "\\:") || strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("invalid zip path %q", raw)
	}
	clean := path.Clean(raw)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean != raw {
		return "", fmt.Errorf("non-canonical or escaping zip path %q", raw)
	}
	return clean, nil
}

func buildCurseForgeZip(outPath string, cfg PackConfig, version, lwjglCurseZip string, mods []localFile, overridesDir string) error {
	zr, err := zip.OpenReader(lwjglCurseZip)
	if err != nil {
		return fmt.Errorf("open lwjgl3ify curse zip: %w", err)
	}
	defer func() { _ = zr.Close() }()

	staged := make(map[string]zipEntry)
	var additionsRaw []byte
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		clean, err := validateZipRelPath(f.Name)
		if err != nil {
			return fmt.Errorf("lwjgl3ify curse zip: %w", err)
		}
		if clean == "manifest-additions.json" {
			rc, openErr := f.Open()
			if openErr != nil {
				return openErr
			}
			additionsRaw, err = io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				return err
			}
			continue
		}
		if !strings.HasPrefix(clean, "overrides/") {
			continue
		}
		if _, dup := staged[clean]; dup {
			return fmt.Errorf("duplicate entry %q in lwjgl3ify curse zip", clean)
		}
		staged[clean] = zipEntry{zipSrc: f, modTime: f.Modified}
	}

	if additionsRaw == nil {
		return fmt.Errorf("manifest-additions.json missing from %s", lwjglCurseZip)
	}
	var additions map[string]any
	if err := json.Unmarshal(additionsRaw, &additions); err != nil {
		return fmt.Errorf("parse manifest-additions.json: %w", err)
	}
	mcAdditions, ok := additions["minecraft"].(map[string]any)
	if !ok {
		return fmt.Errorf("manifest-additions.json missing minecraft object")
	}
	if _, ok := mcAdditions["javaVersion"].(float64); !ok {
		return fmt.Errorf("manifest-additions.json missing numeric minecraft.javaVersion")
	}
	rawPatches, ok := mcAdditions["patches"].([]any)
	if !ok || len(rawPatches) == 0 {
		return fmt.Errorf("manifest-additions.json missing minecraft.patches")
	}
	for _, p := range rawPatches {
		ps, ok := p.(string)
		if !ok || ps == "" {
			return fmt.Errorf("manifest-additions.json contains non-string patch entry")
		}
		if _, exists := staged["overrides/"+ps]; !exists {
			return fmt.Errorf("patch %q listed in manifest-additions.json missing from overrides/", ps)
		}
	}

	mc := map[string]any{
		"version": defaultMCVersion,
		"modLoaders": []map[string]any{
			{"id": defaultForgeID, "primary": true},
		},
		"recommendedRam": cfg.RecommendedRAM,
	}
	for k, v := range mcAdditions {
		mc[k] = v
	}

	manifest := map[string]any{
		"minecraft":       mc,
		"manifestType":    "minecraftModpack",
		"manifestVersion": 1,
		"name":            cfg.Name,
		"version":         version,
		"author":          cfg.Author,
		"files":           []any{},
		"overrides":       "overrides",
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	manifestBytes = append(manifestBytes, '\n')
	staged["manifest.json"] = zipEntry{data: manifestBytes, modTime: time.Now().UTC()}

	for _, m := range mods {
		info, err := os.Stat(m.path)
		if err != nil {
			return err
		}
		staged[path.Join("overrides/mods", m.name)] = zipEntry{diskPath: m.path, modTime: info.ModTime()}
	}

	if err := stageOverridesDir(staged, overridesDir, "overrides"); err != nil {
		return err
	}

	return writeZipAtomic(outPath, staged)
}

func buildMultiMCZip(outPath string, cfg PackConfig, version, lwjglMultiMCZip string, mods []localFile, overridesDir string) error {
	zr, err := zip.OpenReader(lwjglMultiMCZip)
	if err != nil {
		return fmt.Errorf("open lwjgl3ify multimc zip: %w", err)
	}
	defer func() { _ = zr.Close() }()

	root := cfg.Name
	staged := make(map[string]zipEntry)
	hasMMCPack := false
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		clean, err := validateZipRelPath(f.Name)
		if err != nil {
			return fmt.Errorf("lwjgl3ify multimc zip: %w", err)
		}
		if clean == "mmc-pack.json" {
			hasMMCPack = true
		}
		target := path.Join(root, clean)
		if _, dup := staged[target]; dup {
			return fmt.Errorf("duplicate entry %q in lwjgl3ify multimc zip", clean)
		}
		staged[target] = zipEntry{zipSrc: f, modTime: f.Modified}
	}
	if !hasMMCPack {
		return fmt.Errorf("mmc-pack.json missing from %s", lwjglMultiMCZip)
	}

	// Prism Launcher reads JVM flags from patches/me.eigenraven.lwjgl3ify.launchargs.json automatically.
	instanceCfg := fmt.Sprintf(`InstanceType=OneSix
JoinServerOnLaunch=false
OverrideCommands=false
OverrideConsole=false
OverrideGameTime=false
OverrideJavaArgs=false
OverrideJavaLocation=false
OverrideMemory=false
OverrideNativeWorkarounds=false
OverrideWindow=false
name=%s %s
notes=
`, cfg.Name, version)
	staged[path.Join(root, "instance.cfg")] = zipEntry{
		data:    []byte(instanceCfg),
		modTime: time.Now().UTC(),
	}

	for _, m := range mods {
		info, err := os.Stat(m.path)
		if err != nil {
			return err
		}
		staged[path.Join(root, ".minecraft/mods", m.name)] = zipEntry{diskPath: m.path, modTime: info.ModTime()}
	}

	if err := stageOverridesDir(staged, overridesDir, path.Join(root, ".minecraft")); err != nil {
		return err
	}

	return writeZipAtomic(outPath, staged)
}

func stageOverridesDir(staged map[string]zipEntry, overridesDir, targetPrefix string) error {
	info, err := os.Stat(overridesDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("overrides path %s is not a directory", overridesDir)
	}

	return filepath.WalkDir(overridesDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(overridesDir, p)
		if err != nil {
			return err
		}
		clean, err := validateZipRelPath(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		staged[path.Join(targetPrefix, clean)] = zipEntry{diskPath: p, modTime: fi.ModTime()}
		return nil
	})
}

func writeZipAtomic(outPath string, staged map[string]zipEntry) error {
	outDir := filepath.Dir(outPath)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}

	tmp, err := os.CreateTemp(outDir, ".pack-*.zip.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	zw := zip.NewWriter(tmp)
	names := make([]string, 0, len(staged))
	for name := range staged {
		names = append(names, name)
	}
	slices.Sort(names)

	for _, name := range names {
		entry := staged[name]
		hdr := &zip.FileHeader{
			Name:     name,
			Method:   zip.Deflate,
			Modified: entry.modTime,
		}
		if hdr.Modified.IsZero() {
			hdr.Modified = time.Now().UTC()
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return fmt.Errorf("create zip entry %s: %w", name, err)
		}
		switch {
		case entry.data != nil:
			if _, err := io.Copy(w, bytes.NewReader(entry.data)); err != nil {
				return fmt.Errorf("write zip entry %s: %w", name, err)
			}
		case entry.zipSrc != nil:
			rc, err := entry.zipSrc.Open()
			if err != nil {
				return fmt.Errorf("open source zip entry %s: %w", name, err)
			}
			_, copyErr := io.Copy(w, rc)
			_ = rc.Close()
			if copyErr != nil {
				return fmt.Errorf("copy source zip entry %s: %w", name, copyErr)
			}
		case entry.diskPath != "":
			f, err := os.Open(entry.diskPath)
			if err != nil {
				return fmt.Errorf("open %s: %w", entry.diskPath, err)
			}
			_, copyErr := io.Copy(w, f)
			_ = f.Close()
			if copyErr != nil {
				return fmt.Errorf("copy %s: %w", entry.diskPath, copyErr)
			}
		}
	}

	if err := zw.Close(); err != nil {
		return fmt.Errorf("finalize zip: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return err
	}
	ok = true
	return nil
}

func writeSHA256Sums(outPath string, filePaths ...string) error {
	var b strings.Builder
	for _, p := range filePaths {
		sum, err := sha256File(p)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s  %s\n", sum, filepath.Base(p))
	}
	return os.WriteFile(outPath, []byte(b.String()), 0o644)
}
