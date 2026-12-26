# 1.7.10-assembler

Minecraft 1.7.10 (`Forge 10.13.4.1614` + `lwjgl3ify`) 向けの最適化ベース Modpack **Optimized 1.7.10** を公式 GitHub Releases から取得し、`curseforge.zip` と `multimc.zip` を自動生成するリポジトリです。

## 含まれる Mod

[`pack.json`](pack.json) に定義された 14 リポジトリの最新リリースから本体 `.jar`（および `lwjgl3ify` の `-curse.zip` / `-multimc.zip`）を取得します。

- `GTNewHorizons/lwjgl3ify`
- `GTNewHorizons/Angelica`
- `GTNewHorizons/Hodgepodge`
- `embeddedt/ArchaicFix`
- `jss2a98aj/BugTorch`
- `GTNewHorizons/CoreTweaks`
- `GTNewHorizons/supernova`
- `FalsePattern/EndlessIDs`
- `LegacyModdingMC/UniMixins`
- `GTNewHorizons/GTNHLib`
- `FalsePattern/FalsePatternLib`
- `LegacyModdingMC/ChunkAPI`
- `GTNewHorizons/CodeChickenCore`
- `GTNewHorizons/NotEnoughItems`

## 使い方

### GitHub Actions（自動更新）

- **CI** (`.github/workflows/ci.yml`): `main` への push / PR で `go vet` と `go test -race` を実行します。
- **Release** (`.github/workflows/release.yml`): 毎日 09:00 JST (`0 0 * * *` UTC) に各リポジトリの最新タグを確認し、前回リリースの `build-manifest.json` から差分があるときだけ日付タグ（`vYYYY.MM.DD`）で GitHub Release を自動作成します。手動実行 (`workflow_dispatch`) や `v*` タグ push でも実行できます。

### ローカル実行

```bash
go build -o modpack-assembler .
./modpack-assembler build --version 2026.12.26 --out dist
```

`dist/curseforge.zip`, `dist/multimc.zip`, `dist/build-manifest.json`, `dist/SHA256SUMS.txt`, `dist/release-notes.md` が生成されます。設定ファイルを同梱したい場合はリポジトリ直下に `overrides/`（例: `overrides/config/...`）を置いてください。
