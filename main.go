package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// exitNoChanges signals to CI workflows that no mod or config changed since the previous release.
const exitNoChanges = 2

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	ctx := context.Background()
	var err error
	var code int

	switch os.Args[1] {
	case "resolve":
		code, err = runResolve(ctx, os.Args[2:])
	case "build":
		err = runBuild(ctx, os.Args[2:])
	case "-h", "--help", "help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	if code != 0 {
		os.Exit(code)
	}
}

func printUsage() {
	fmt.Print(`modpack-assembler - assemble Optimized 1.7.10 curseforge.zip and multimc.zip

Usage:
  modpack-assembler resolve [--pack pack.json] [--overrides overrides] [--prev prev.json] [--out resolved.json] [--exit-code]
  modpack-assembler build   [--pack pack.json] [--overrides overrides] [--version YYYY.MM.DD] [--out dist] [--cache .cache] [--prev prev.json]
`)
}

func runResolve(ctx context.Context, args []string) (int, error) {
	fs := flag.NewFlagSet("resolve", flag.ContinueOnError)
	var (
		packPath     string
		overridesDir string
		prevPath     string
		outPath      string
		exitCode     bool
	)
	fs.StringVar(&packPath, "pack", "pack.json", "path to pack.json")
	fs.StringVar(&overridesDir, "overrides", "overrides", "path to local overrides directory")
	fs.StringVar(&prevPath, "prev", "", "previous build-manifest.json for diff detection")
	fs.StringVar(&outPath, "out", "", "optional path to write resolved manifest JSON")
	fs.BoolVar(&exitCode, "exit-code", false, "exit with code 2 when there are no changes vs --prev")
	if err := fs.Parse(args); err != nil {
		return 0, err
	}

	cfg, cfgHash, err := loadPackConfig(packPath)
	if err != nil {
		return 0, err
	}

	gh := newGitHubClient("")
	manifest, err := resolvePack(ctx, gh, cfg, cfgHash, overridesDir)
	if err != nil {
		return 0, err
	}

	prev, err := loadOptionalManifest(prevPath)
	if err != nil {
		return 0, err
	}
	changed, notes := diffManifests(prev, manifest)

	if outPath != "" {
		if err := writeJSONFile(outPath, manifest); err != nil {
			return 0, err
		}
	}

	fmt.Print(notes)
	if exitCode && !changed {
		fmt.Fprintln(os.Stderr, "no changes detected")
		return exitNoChanges, nil
	}
	return 0, nil
}

func runBuild(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	var (
		packPath     string
		overridesDir string
		version      string
		outDir       string
		cacheDir     string
		prevPath     string
	)
	fs.StringVar(&packPath, "pack", "pack.json", "path to pack.json")
	fs.StringVar(&overridesDir, "overrides", "overrides", "path to local overrides directory")
	fs.StringVar(&version, "version", time.Now().UTC().Format("2006.01.02"), "pack version string")
	fs.StringVar(&outDir, "out", "dist", "output directory")
	fs.StringVar(&cacheDir, "cache", ".cache", "download cache directory")
	fs.StringVar(&prevPath, "prev", "", "previous build-manifest.json for changelog diff")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, cfgHash, err := loadPackConfig(packPath)
	if err != nil {
		return err
	}

	gh := newGitHubClient(cacheDir)
	manifest, err := resolvePack(ctx, gh, cfg, cfgHash, overridesDir)
	if err != nil {
		return err
	}
	manifest.Version = version
	manifest.GeneratedAt = time.Now().UTC().Format(time.RFC3339)

	var (
		modFiles         = make([]localFile, 0, len(manifest.Mods))
		lwjglCursePath   string
		lwjglMultiMCPath string
	)

	for i := range manifest.Mods {
		m := &manifest.Mods[i]
		fmt.Printf("[%s@%s] %s\n", m.Repo, m.Tag, m.Jar.Name)
		jarPath, jarSum, err := gh.DownloadToCache(ctx, m.Repo, m.Tag, ReleaseAsset{
			Name:        m.Jar.Name,
			DownloadURL: m.Jar.URL,
		})
		if err != nil {
			return err
		}
		m.Jar.SHA256 = jarSum
		modFiles = append(modFiles, localFile{name: m.Jar.Name, path: jarPath})

		if m.CurseZip != nil {
			fmt.Printf("[%s@%s] %s\n", m.Repo, m.Tag, m.CurseZip.Name)
			p, sum, err := gh.DownloadToCache(ctx, m.Repo, m.Tag, ReleaseAsset{
				Name:        m.CurseZip.Name,
				DownloadURL: m.CurseZip.URL,
			})
			if err != nil {
				return err
			}
			m.CurseZip.SHA256 = sum
			lwjglCursePath = p
		}
		if m.MultiMCZip != nil {
			fmt.Printf("[%s@%s] %s\n", m.Repo, m.Tag, m.MultiMCZip.Name)
			p, sum, err := gh.DownloadToCache(ctx, m.Repo, m.Tag, ReleaseAsset{
				Name:        m.MultiMCZip.Name,
				DownloadURL: m.MultiMCZip.URL,
			})
			if err != nil {
				return err
			}
			m.MultiMCZip.SHA256 = sum
			lwjglMultiMCPath = p
		}
	}

	curseOut := filepath.Join(outDir, "curseforge.zip")
	multimcOut := filepath.Join(outDir, "multimc.zip")
	if err := buildCurseForgeZip(curseOut, cfg, version, lwjglCursePath, modFiles, overridesDir); err != nil {
		return err
	}
	if err := buildMultiMCZip(multimcOut, cfg, version, lwjglMultiMCPath, modFiles, overridesDir); err != nil {
		return err
	}

	if err := writeJSONFile(filepath.Join(outDir, "build-manifest.json"), manifest); err != nil {
		return err
	}
	if err := writeSHA256Sums(filepath.Join(outDir, "SHA256SUMS.txt"), curseOut, multimcOut); err != nil {
		return err
	}

	prev, err := loadOptionalManifest(prevPath)
	if err != nil {
		return err
	}
	_, notes := diffManifests(prev, manifest)
	if err := os.WriteFile(filepath.Join(outDir, "release-notes.md"), []byte(notes), 0o644); err != nil {
		return err
	}

	fmt.Printf("Built %s and %s\n", curseOut, multimcOut)
	return nil
}

func loadOptionalManifest(p string) (*BuildManifest, error) {
	if p == "" {
		return nil, nil
	}
	m, err := loadBuildManifest(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return m, err
}

func writeJSONFile(outPath string, v any) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(outPath, b, 0o644)
}
