# zpkg

ZIGNOS のソースベースパッケージマネージャ(Go 単一バイナリ)。KISS Linux の `kiss` を
出発点に、USE フラグ・スロット・binpkg・トランザクション・リリースチャンネル・
再現可能ビルドまで実装した **v0.2.0**。
設計の詳細は zignos リポジトリの `docs/design-pkg.md` を参照。

## コミュニティ

質問は [Discord](https://discord.gg/YSVZM5jH75) または
[ZIGNOS フォーラム](https://github.com/studio-nosa-tech/zignos/discussions)、
不具合は [Issue](https://github.com/studio-nosa-tech/zpkg/issues) へ。

## ビルドとテスト

```sh
go build -o zpkg ./cmd/zpkg
go vet ./...
go test ./...
```

## クイックスタート(テストレシピ)

```sh
export ZPKG_ROOT=/tmp/zpkg-test
export ZPKG_REPOS="$PWD/testdata/repos/core"
go build -o zpkg ./cmd/zpkg

./zpkg install hello2        # 依存 hello を先にビルド→インストール
$ZPKG_ROOT/bin/hello2
./zpkg list
./zpkg remove hello2 && ./zpkg remove hello

./zpkg install dl-test       # 実ダウンロード + sha256 検証 + 展開の経路テスト
./zpkg remove dl-test
./zpkg install hello && ./zpkg install hello-conflict   # "bin/hello: already owned by hello" で失敗
./zpkg remove hello
```

インストール時は emerge 風のフェーズ表示になる:

```
These are the packages that will be installed, in order:
  [1] hello-1.0.0 (dependency)  USE=""
  [2] hello2-1.0.0              USE=""

Total: 2 packages (1 target, 1 dependency)

>>> Building hello-1.0.0
>>> Built hello-1.0.0 (2 files) in 100ms
>>> Installing (1 of 2) hello-1.0.0
>>> Installed hello-1.0.0
...
```

注意: Windows の開発ホストでは `ZPKG_REPOS` の区切りは `;`(Unix は `:`)。

## コマンド

| コマンド | 動作 |
|---|---|
| `depends [-r] <pkg>...` | 依存(と makedepends)を含むビルド順。`-r` はインストール済みの逆依存を表示 |
| `build [-f] [--no-sandbox] [--clean] [--repro-check] <pkg>...` | fetch → 検証 → destroot まで(インストールしない)。build は既定で bubblewrap 内。`--clean` は work を削除、`--repro-check` は 2 回ビルドして manifest 比較 |
| `install [-f] [-p] [--asdeps] [--no-sandbox] [--clean] [--repro-check] <pkg>...` | 必要ならビルドして `$ZPKG_ROOT` へ。`-p` は pretend、`--asdeps` は world に追加しない。`--clean` / `--repro-check` はキャッシュを使わずソースビルド |
| `upgrade [-p] [-y] [--newuse] [--prune] [--allow-downgrade] [--channel <ch>] [--verify] [pkg]...` | world(または指定 pkg)を選択チャンネルの版へ。変更一覧・依存差分・警告を表示し、新規依存を先にインストールしてから全ビルド成功後にアップグレードをインストール。`--newuse` は USE 変更時に再ビルド、`--prune` は孤立依存を削除、`--allow-downgrade` はダウングレードを許可、`--verify` は全ファイルの sha256 を検証 |
| `remove [-f] <pkg[@slot]>...` | `pkg@slot` はそのスロットだけ、`pkg` は全スロットを削除し world から除去。逆依存がある場合は停止(`-f` で強制) |
| `list` | インストール済み一覧(`name@slot` 表示) |
| `info <pkg[@slot]>...` | インストール済みメタデータと利用可能な全バージョン/スロット |
| `owner <path>...` | パスの所有パッケージ |
| `world` | 明示インストール一覧(`name@slot` はその slot のみ表示) |
| `orphans [--json]` / `orphans --prune [-y]` | world から到達できないインストール済みパッケージを全 slot について検出。`--prune` は依存される側を後に削除し、孤児集合外に依存先があるものと循環は残す。`-y` が無い場合は削除計画のみ |
| `search <term>` | レシピ検索(バージョン/スロットごと) |
| `use [flag\|-flag]...` / `use --package <pkg> ...` | USE フラグの表示・編集(グローバル / package.use) |
| `mkindex [--key <private>] [--generation N] [--expires ...] [dir]` | binpkg リポジトリ用 `index.json` を生成。`--key` で署名し `keys/<keyid>.pub` も出力 |
| `sync [--from <src>] [--dest <dir>] [--git] [--branch <name>] [--channel <name>] [-n] [--allow-unsigned]` | レシピツリー全体を stage3/レシピ tarball・ディレクトリ・URL・git リポジトリから置換。署名付き `recipes.manifest` を検証。`--channel` は tarball/ディレクトリ指定時に 1 チャンネルだけを差し替え、他のチャンネルは残す(混在ツリーのため全体 manifest と `.zpkg-git` は削除) |
| `bump --check [pkg...]` / `bump <pkg> [ver] --apply` | 上流の新バージョンを検出し、`version` / `sources` / `checksums` / `build` / `revision` を更新。`update.conf` が無いレシピも `version` と `sources` から検出方法を自動推論する(下記) |
| `bump --all-packages [--channel CH\|--all-channels] --apply [--build] [--commit] [--pr] [--yes]` | 全レシピを一斉に検出・適用。`manual` / `blocked` などはスキップし、PR は 1 本にまとめる |
| `overlay add <name> [url] [--branch B] [--priority N] [--allow-unsigned] [--no-sync]` | 追加のレシピリポジトリを登録して同期。`zignos-menu` は URL 組み込み |
| `overlay list` / `sync [name]` / `remove <name> [--keep-tree]` | オーバーレイの一覧・更新・削除 |
| `key generate --private <path> [--public <path>]` | Ed25519 署名鍵ペアを生成(秘密鍵 0600) |
| `key import <pubkey>...` | 公開鍵を trusted.d に登録 |
| `key list` / `key remove <keyid>` | 信頼済み鍵の一覧 / 削除 |
| `sign --key <private> <file>...` | `<file>.sig`(detached Ed25519 署名)を生成 |
| `verify <file>...` | `<file>.sig` を trusted.d の鍵で検証 |
| `sign-recipes --key <private> [--generation N] [--expires ...] [dir]` | レシピツリーの `recipes.manifest` と署名を生成 |
| `provenance <pkg>...` | 記録済みのビルド来歴(JSON)を表示 |
| `sbom <pkg>...` / `sbom --system [-o <file>]` | SPDX 2.3 SBOM の表示・出力 |
| `log [-p] <pkg>...` | ビルドログの表示(`-p` はパスだけ) |
| `channel [stable\|testing\|unstable]` | 実効チャンネルと利用可能なツリーを表示。引数付きで `/etc/zpkg/make.conf` の `CHANNEL=` を更新 |
| `recover` | 中断したトランザクションの修復(install はロールバック、remove は完了) |

`-f` は「インストール済みでも処理する」フラグで、**binpkg キャッシュは無視しない**。
同じ version+revision+実効 USE の binpkg があればそれを使うので、レシピ内容を
変えたときは `revision` を上げる。`--clean` / `--repro-check` は明示的にソース
ビルドするため、キャッシュ済み binpkg を使わない。

## レシピツリーの更新

stage3 に同梱される `/usr/share/zignos/recipes` はスナップショットなので、
新しいパッケージを使うにはレシピツリーを更新する。`sync` は新しいツリーを
一時領域で検証してから原子的に置き換える(失敗時は旧ツリーを維持)。

```sh
# 新しい stage3 tarball から(レシピ部分だけを展開する)
zpkg sync --from /path/to/zignos-stage3-20261119-r6.tar.xz

# レシピだけの tarball / 展開済みディレクトリ / URL も可
zpkg sync --from /path/to/zignos-recipes.tar.xz
zpkg sync --from ./zignos-recipes
zpkg sync --from https://example.invalid/zignos-recipes.tar.xz

# 検証だけ
zpkg sync --from ./zignos-recipes -n
```

git リポジトリを既定の取得元にする場合は `--git` を付ける。stage3 の
`/etc/zpkg/sync.conf` は既定で GitHub のレシピリポジトリを指す。

```sh
zpkg sync --git
zpkg sync --git --from https://github.com/studio-nosa-tech/zignos-recipes
```

git モードでは、置換先の `.zpkg-git` に記録した commit と
`git ls-remote` のリモート HEAD を比較する。同じなら何も取得せず
`Recipe tree is up to date` を表示し、変わっているときだけ shallow clone
して検証後に原子的に置換する。`RECIPEGIT=1` / `RECIPEBRANCH=main` を
`/etc/zpkg/sync.conf` に書けば `--git` を省略できる。private リポジトリは
git の credential helper か SSH 鍵が必要。

`--from` を省略すると `ZPKG_RECIPE_URL`、次に `/etc/zpkg/sync.conf` の
`RECIPEURL=` を使う。`--dest` で置換先を変更できる(既定:
`$ZPKG_ROOT/usr/share/zignos/recipes`)。stage3 の tarball を渡した場合、
`usr/share/zignos/recipes` 以外は展開しない。

`sync` は新しいツリーの `recipes.manifest` を trusted key で検証してから
置換する。署名がない場合は既定で拒否し、開発時のみ `--allow-unsigned`
(または `ZPKG_ALLOW_UNSIGNED=1`)で許可する。署名が存在して壊れている
場合は `--allow-unsigned` でも拒否する。

チャンネルツリー(`stable/` / `testing/` / `unstable/` の下に `core/` と
`main/`)も同じコマンドで同期できる。stage3 は stable だけを同梱するため、
testing / unstable を使う場合は全チャンネル入りのレシピ tarball を
`zpkg sync` で取り込む。従来のフラットツリー(`core/` / `main/` 直下)も
stable として引き続き受理する。

## レシピのバージョン更新 (zpkg bump)

`version` / `sources` / `checksums` を上流リリースごとに手で書き換える代わりに、
`zpkg bump` が上流を検出して差分を作る。検出方法は `update.conf` があれば
それを使い、無ければレシピの `version` と単一の `sources` から自動推論する。
GitHub の archive / release URL と、版を含むファイル名の一覧 URL に対応する。

全チャンネルの全レシピが `--check` の対象になる。上流の形が特殊で推論できない
レシピ(メタパッケージ、複数ソース、コミット固定、独自形式のタグなど)だけが
`manual` と表示され、`update.conf` を足せば自動検出に参加できる。`update.conf`
は推論を上書きするためのもので、`TYPE=manual` は明示的な除外になる。

これにより、レシピを追加する人も保守する人も同じ手順で更新候補を確認できる、
**誰でも開発に協力できるわかりやすい仕組み**になっている。

```sh
# 検出だけ(読み取り専用)。--json は CI 向け、--exit-code は更新ありで終了コード 2
zpkg bump --check --all-channels
zpkg bump --check --channel testing curl mesa --json

# 明示バージョンで適用(update.conf が無くても使える)
zpkg bump hwdata 0.413 --channel stable --apply

# 上流検出で適用し、ビルドまで検証する
zpkg bump --check --channel testing          # まず確認
zpkg bump mesa --channel testing --apply --build

# コミット / PR(PR は --build と --yes が必須)
zpkg bump mesa --channel testing --apply --build --commit
zpkg bump mesa --channel testing --apply --build --pr --yes
```

### 全パッケージを一斉に適用

`--all-packages` を付けると、選択したチャンネルの全レシピを検出し、`--apply` で
更新可能なものをまとめて適用する。

```sh
# testing の全レシピを検出して適用し、ビルドまで検証
zpkg bump --all-packages --channel testing --apply --build

# 全チャンネルを一括で PR にする(1 ブランチ・1 PR)
zpkg bump --all-packages --all-channels --apply --build --pr --yes
```

- `manual` / `no-update` / `blocked` / `downgrade` / `error` のレシピは変更せず、
  一覧と `Summary` に残る
- `--build` は depends / makedepends がインストール済みか先に確認する。不足が
  あると、明示指定では実行前にエラー、`--all-packages` ではそのレシピを
  `blocked` にして他を続行する(チェックはパッケージ単位)
- 1 つのレシピの検出・取得・検証に失敗しても他は続行する(適用前に失敗した
  ものは書き込まれない)
- `--build` で 1 つでもビルドに失敗したら、そのバッチ全体をロールバックする
- `--pr` は適用した全レシピを 1 ブランチ・1 PR にまとめる(`--build` と
  `--yes` が必須)
- `--all-channels` は一括 PR 用。マージはチャンネルごとに
  unstable → testing → stable の順で確認する

### 実行中の進捗

`--check` / `--apply` の間は stderr に進捗を出す。端末では検出行をその場で
更新し、パイプやログでは 1 行ずつ残す。

```text
>>> Checking [12/480] testing/curl
>>> Preparing [3/24] testing/curl
>>> Building [3/24] testing/curl
>>> Built [3/24] testing/curl in 42.1s
```

`--json` の計画 JSON は stdout のままなので、進捗と混ざらない。

### `--pr` と GitHub CLI

`--pr --yes` はブランチを push したうえで PR を作る。`gh` が PATH にあれば
`gh pr create` で自動作成し、無ければ compare URL を表示する。stage3 には
既定で `gh` は入っていない。

`github-cli` を入れてログインしてから実行するのが推奨。

```sh
zpkg install github-cli
gh auth login
zpkg bump --all-packages --channel testing --apply --build --pr --yes
```

`gh` が未ログインなどで失敗した場合も、ブランチは push 済みで compare URL が
表示される。CI では `GH_TOKEN` / `GITHUB_TOKEN` を使える。

### 安全装置

- `--check` はレシピを書き換えない。`--apply` を明示したときだけ書く。
- 書き込み前に、新しいソースを実際に取得して sha256 を計算し、書き換え後の
  レシピを一時ディレクトリで `recipe.LoadDir` により再検証する。
- 複数レシピは「全部 prepare → 全部 write → 全部 build」の順で処理する。
  途中で失敗したら、書き込んだ全ファイルをバックアップから戻す。
- `.git` があるツリーでは作業ツリーが汚れていると拒否する(`--force` で回避)。
  ダウングレードは既定で拒否(`--allow-downgrade`)、同一バージョンは
  `--accept-retag` を付けたときだけ checksums を再計算する。
- `--build` は書き換え後のレシピを実際にビルドし、失敗したらロールバックする。
  `--pr` は `--build` と `--yes` を要求し、ブランチを push したうえで gh が
  あれば PR を作成、無ければ compare URL を表示する。gh は `github-cli`
  レシピで導入できる。自動マージはしない。
- `SERIES` を外れた候補は拒否する(`--allow-series-change` で明示許可)。
- ビルドスクリプト内の旧バージョン文字列は既定で書き換える。書き換えられない
  ハードコード (`$ZPKG_SRC/foo-1.2` など) を検出したらエラーにする。
  `BUILD_REWRITE=0` / `--no-build-rewrite` で無効化できる。

`revision` は上流バージョンが変わった時点で削除する(チャンネル固有の
リビジョンは新しい版には引き継がない)。保持する場合は `--keep-revision`。

### 依存の最低バージョン検査

`--apply` は新しいソースの `configure.ac` / `CMakeLists.txt` / `meson.build`
から最低依存バージョンを抽出し、`depends` / `makedepends` に宣言されている
依存が recipe tree の版で満たせるか確認する。満たせない場合はレシピを書かずに
停止する。ビルド時の「configure で初めて落ちる」を防ぐためのゲート。

```sh
zpkg bump libxslt 1.1.45 --channel testing --apply
# libxslt: upstream requires libxml2 >= 2.15.1 (configure.ac:407; tree: 2.13.9)
# ...; update the dependencies first or use --ignore-requirements

# 明示的に上書きする
zpkg bump libxslt 1.1.45 --channel testing --apply --ignore-requirements
```

明示パッケージなら、書き込みなしで同じ検査ができる。

```sh
zpkg bump --check --check-deps libxslt 1.1.45 --channel testing
```

- モジュール名→レシピ名は recipe tree 直下の `pkgconfig.map` と zpkg の
  組み込み表で解決する。未対応モジュールは警告で、ブロックしない。
- そのレシピの `depends` / `makedepends` に実際に宣言されている依存だけを
  ブロック対象にする。条件付き依存や無効化した機能の誤検知を避けるため。
- 全件の `--check --all-channels` はソースを取得しない(軽いまま)。
  深い検査は `--apply` と明示パッケージの `--check-deps` だけ。
- 現時点では最低バージョンのみ。soname / ABI 変更の検出は未対応。

### update.conf

`TYPE` ごとに使うキーが異なる。値は `KEY=VALUE`、`#` で始まる行はコメント。
`SOURCE_TEMPLATE` は 1 ソース用、複数ソースは `SOURCE1`..`SOURCE16` を使う
(併用不可)。テンプレートでは `${VERSION}` `${TAG}` `${MAJOR}` `${MINOR}`
`${SERIES}` `${NAME}` が使える。

| TYPE | 必須 | 主なキー |
|---|---|---|
| `github` | `REPO`, `TAG_REGEX` | Releases API とタグを統合して検出。`PRERELEASE=1` で rc も候補に |
| `kernel` | `SERIES` | kernel.org の `releases.json`。`SERIES=mainline` は mainline、`6.18` などはその系列。`COMPANION=linux-headers` で同伴レシピも同じ版に更新 |
| `url` | `URL`, `REGEX` | 一覧ページを正規表現で走査。`REGEX` のキャプチャ 1 つを版として使う |
| `self` | `ARCHIVE` | 自前アーカイブ。`--source` と明示バージョンが必要 |
| `manual` | — | 自動検出しない(同伴更新専用のレシピなど) |

`SERIES` は版の接頭辞で固定する。Mesa のように上流がブランチを維持する
パッケージでは `26.2`(stable)/`26.3`(testing) を設定し、ブランチ内の
パッチだけを拾う。`PRERELEASE=1` は rc を許可する(既定は除外)。

例:

```ini
# testing/desktop/mesa/update.conf
TYPE=url
URL=https://archive.mesa3d.org/
REGEX=mesa-([0-9]+\.[0-9]+\.[0-9]+)\.tar\.xz
SOURCE_TEMPLATE=https://archive.mesa3d.org/mesa-${VERSION}.tar.xz
SERIES=26.3
```

```ini
# testing/core/linux/update.conf
TYPE=kernel
SERIES=7.3
SOURCE_TEMPLATE=https://cdn.kernel.org/pub/linux/kernel/v${MAJOR}.x/linux-${VERSION}.tar.xz
COMPANION=linux-headers
```

### CI

`--check --json --exit-code` は更新があるとき終了コード 2 を返す。リポジトリの
`bump-check.yml` はこれを使って日次で検出し、結果を artifact に残す。
GitHub ホステッドランナーではパッケージのビルドは行わない。`--build` と
`--pr` はビルド環境(ビルドホスト)で実行する。

## オーバーレイ (ZIGNOS MENU)

オーバーレイは公式ツリーに重ねる追加のレシピリポジトリ。ZIGNOS では公式の
**ZIGNOS MENU** (`zignos-menu`) を用意している。公式 URL は組み込み。

```sh
sudo zpkg overlay add zignos-menu   # 登録して同期
zpkg overlay list                   # 優先度・状態・パッケージ数
sudo zpkg install <pkg>             # 公式ツリーと同じ
sudo zpkg overlay sync              # 最新へ更新
sudo zpkg overlay remove zignos-menu
```

登録内容は `/etc/zpkg/overlays.d/<name>.conf`、ツリーは
`$ZPKG_ROOT/var/lib/zpkg/overlays/<name>` に置く。

```ini
URL=https://github.com/studio-nosa-tech/zignos-menu.git
BRANCH=main
PRIORITY=10
ALLOW_UNSIGNED=1
ENABLED=1
```

- 有効なオーバーレイは公式ツリーより先に検索する。`PRIORITY` が大きいほど
  優先(既定 10)。同じパッケージキー (`name@slot`) は最初のリポジトリが勝ち、
  そのリポジトリの全バージョンが候補になる。
- ツリー側の `overlay.conf` の `CATEGORIES=` はカテゴリディレクトリ
  (ZIGNOS MENU は `apps games tools`)、`CHANNELS=` は対象チャンネル
  (空欄 = 全チャンネル)。
- 署名付きオーバーレイは `recipes.manifest` を trusted key で検証し、
  generation のロールバックも拒否する。`ZIGNOS MENU` は現在未署名で、
  `overlay add zignos-menu` が `ALLOW_UNSIGNED=1` を記録する。
- インストールしたパッケージには `meta.json` と provenance に
  オーバーレイ名が残る。`zpkg search` / `info` は `zignos-menu/apps` のように表示する。
- オーバーレイを削除してもインストール済みパッケージは残る。レシピが無い
  パッケージは installed-only として依存解決に参加し、`upgrade` は警告を
  出して再ビルドしない。再ビルドするにはオーバーレイを戻す。

## リリースチャンネル

ZIGNOS のレシピツリーは3つのチャンネルを持つ。

| チャンネル | 用途 |
|---|---|
| `stable` | 安定版。既定。stage3 / イメージに同梱 |
| `testing` | 次期 stable の検証 |
| `unstable` | 開発中の最新版 |

選択は `/etc/zpkg/make.conf` の `CHANNEL=` で行う(既定 `stable`)。

```ini
# /etc/zpkg/make.conf
CHANNEL=testing
CFLAGS="-O2 -pipe"
```

`ZPKG_CHANNEL` 環境変数は1回の実行だけ上書きする。`zpkg upgrade --channel`
も同じで、設定ファイルは変更しない。永続的に切り替える場合は
`zpkg channel testing` を使う(他の設定行は保持される)。

```sh
zpkg channel                  # 実効値と利用可能チャンネル
zpkg channel testing          # make.conf を更新
zpkg upgrade -p               # 差分の確認
zpkg upgrade                  # 実行(確認プロンプトあり)
```

チャンネルごとにレシピの version / revision は独立して上げる。**同じ
version+revision のまま内容だけ変えると binpkg キャッシュが衝突する**ため、
内容を変えたら必ず revision を上げる。チャンネル間で版が同じパッケージは
`zpkg upgrade` では再インストールされない(`zpkg install -f` で強制)。

### upgrade の表示と安全性

`zpkg upgrade` は実行前に次を表示する。

- アップグレード / 新規依存 / 再ビルド / ダウングレードの一覧
- 依存関係の追加・削除・制約変更
- レシピの `upgrade_warning`、主要パッケージのメジャー版本変更、
  新しい conflict、slot 変更、チャンネル変更
- 以前の依存関係にあり、新しい closure では不要になったパッケージ(孤立)。既定では残し、`--prune` で削除
- 合計件数

その後、確認プロンプトを出す。ダウングレードを含む場合は
`--allow-downgrade` が無ければ専用の確認(`[y/N]`)を出す。`--yes` は
通常の確認を省略する。非対話環境では `--yes` が必要。

計画したパッケージのうち、**新しく必要になった依存**(新規インストール)は
先にビルドしてインストールする。その後でアップグレード / 再ビルド /
ダウングレード対象を**すべてビルドしてから**インストールする。新規依存は
追加のみで既存パッケージを置き換えないため、後続のビルドが失敗しても
既存システムは壊れない(先に追加した依存は残る)。インストール失敗時は
そのパッケージだけがロールバックされ、再実行で続きから再開できる。
クラッシュした場合は `zpkg recover` が処理する。完了後は依存関係を
再解決し、変更したパッケージの manifest を検証する(`--verify` で
全ファイルの sha256 も照合)。

## 署名と検証

配布物は Ed25519 の detached signature で検証する。外部の GPG や
`golang.org/x/crypto` には依存しない。

### 鍵

```sh
# リポジトリ/レシピ署名用の鍵ペア(秘密鍵は 0600、既存ファイルは上書きしない)
zpkg key generate --private ~/zignos-signing.key --public ~/zignos-signing.pub

# クライアント: 公開鍵を信頼する(フィンガープリントは別経路で確認する)
zpkg key import zignos-signing.pub
zpkg key list
```

- key ID = Ed25519 公開鍵 32 バイトの SHA-256(64 hex)
- 信頼済み鍵: `$ZPKG_ROOT/etc/zpkg/trusted.d/*.pub`(既定)
- TOFU はしない。`key import` した鍵だけを信頼する
- 秘密鍵が group/other から読める場合、Unix では読み込みを拒否する
- 秘密鍵はレシピツリーや binrepo の中に置かない(`mkindex` / `sign-recipes`
  が拒否する)

### binpkg リポジトリ

推奨レイアウト(従来のフラット配置も読める):

```
binrepo/
├── index.json
├── index.json.sig
├── keys/<keyid>.pub
└── packages/
    ├── gcc.pkg.tar.gz
    ├── gcc.manifest
    └── gcc.meta.json
```

```sh
zpkg mkindex --key ~/zignos-signing.key --generation 42 --expires 90d /srv/binrepo
```

`index.json`(schema 2)は `generation` / `expires` / `keyid` を持ち、
`index.json.sig` がその実バイト列への署名になる。各エントリの
`manifest_sha256` も検証する。クライアントは trusted key による署名、
期限、前回見た generation との比較を行い、改ざん・期限切れ・巻き戻しを
ハードエラーにする(ソースビルドへ黙って逃げない)。

### レシピツリー

```sh
zpkg sign-recipes --key ~/zignos-signing.key --generation 42 --expires 90d .
```

`recipes.manifest` は `.git` と署名自身を除く全 regular file の
path / sha256 / size / mode を列挙する。`sync` は manifest の署名、
全ファイルのハッシュ、manifest にない余計なファイルを検証する。
stage3 に同梱されたツリーでも同じ検証ができる。

### ロールバック対策と期限

- `generation` は単調増加。省略時は既存の index/manifest の +1
- `expires` は RFC3339 または `90d` / `720h`。既定 +90 日
- 最後に受理した generation と SHA-256 を
  `$ZPKG_DB/.security.json` に保存する
- 新しい generation が保存値より小さい → ロールバックとして拒否
- 同じ generation で内容が違う → すり替えとして拒否
- 期限切れ → 拒否。`ZPKG_ALLOW_EXPIRED=1` は期限だけ解除する
  (署名・ロールバック検証は残る)
- `--allow-unsigned` は署名が**存在しない**場合だけ許可する。壊れた署名を
  受け入れる抜け道にはならない

### 検証ポリシー

```ini
# /etc/zpkg/security.conf
TRUSTED_KEYS=/etc/zpkg/trusted.d
ALLOW_UNSIGNED=0
ALLOW_EXPIRED=0
```

環境変数 `ZPKG_TRUSTED_KEYS` / `ZPKG_ALLOW_UNSIGNED` /
`ZPKG_ALLOW_EXPIRED` が設定ファイルより優先される。

## ビルド環境の隔離

レシピの `build` は任意のコマンドを実行できるため、既定で **bubblewrap** の
サンドボックス内で実行する。

- root 全体は読み取り専用(`--ro-bind / /`)。書き込みできるのは
  `$ZPKG_CACHE/build/<pkg>` だけ
- `/tmp`、`/run`、`/var/tmp`、`/var/lib`、`/var/log`、`/root`、`/home`、
  `/mnt`、`/media`、`/srv` は空の tmpfs
- `/etc/ssh`、`/etc/ssl/private`、`/etc/zpkg`、`/etc/NetworkManager/system-connections`、
  `/etc/wpa_supplicant` はマスク。`/etc/shadow`、`/etc/gshadow`、`/etc/sudoers`、
  `/etc/doas.conf`、`/etc/machine-id` は `/dev/null`
- PID / IPC / UTS namespace を分離し、hostname は `zignos-build`
- capability は `CAP_CHOWN` / `CAP_FOWNER` / `CAP_DAC_OVERRIDE` / `CAP_FSETID` /
  `CAP_SYS_CHROOT` のみ(`doas`/`sudo` の chown、setuid、`zignos-mkinitramfs` 用)。
  `CAP_SYS_ADMIN` はないので読み取り専用 root を remount できない
- 環境変数は allowlist(`PATH` / `HOME` / `TMPDIR` / `LANG` / `LC_ALL` /
  `GOCACHE` / `GOPATH` / `ZPKG_*` など)。`http_proxy` 系だけ引き継ぐ
- `ZPKG_ROOT=/` かつ Linux のときだけ適用。それ以外は `auto` なら警告して
  直接ビルド、`require` ならエラー

```sh
ZPKG_SANDBOX=auto      # 既定: bwrap があれば使い、無ければ警告して直接ビルド
ZPKG_SANDBOX=require   # bwrap が無い/使えない場合は失敗
ZPKG_SANDBOX=off       # サンドボックスなし
zpkg build --no-sandbox <pkg>
```

`/etc/zpkg/sandbox.conf`:

```ini
SANDBOX=auto
BUILD_NET=1
#BWRAP=/usr/bin/bwrap
```

### ネットワーク

ビルド時のネットワークは既定で許可する。再現性を重視する場合は
`BUILD_NET=0` / `ZPKG_BUILD_NET=0` で拒否でき、`--unshare-net` が付く。

`/etc/resolv.conf` が `/run` や `/mnt` 配下への symlink でも DNS が使えるように、
解決済みのターゲットを同じパスへ読み取り専用で再 bind する。これがないと
`/run` の tmpfs で symlink が壊れ、Go が `::1:53` にフォールバックして
モジュール取得に失敗する。

レシピの `build_network` ファイル(`1` / `0`)がグローバル設定を上書きする。
Go モジュールを取得する `age` / `fzf` / `restic` は `1` を明示している。

### サンドボックスと chroot

bubblewrap の `pivot_root` は chroot 先が mount point であることを要求する。
`zignos-enter.sh` は private mount namespace を作り、root を bind mount してから
chroot するため、stage3 のディレクトリ chroot でもサンドボックスが動く。
素の `chroot` で入った場合は `auto` が警告して直接ビルドにフォールバックする。

ビルド環境の fingerprint(`name@slot-version` の sha256 と件数)は
`meta.json` と binpkg sidecar に記録され、`zpkg info` で表示される。
サンドボックス内に見えるのはインストール済みシステム全体(読み取り専用)で、
makedepends だけの最小ルートではない。

## 再現可能なビルド

build は `SOURCE_DATE_EPOCH`(既定 `946684800` = 2000-01-01T00:00:00Z)を
基準に実行される。`ZPKG_SOURCE_DATE_EPOCH` → `SOURCE_DATE_EPOCH` →
`/etc/zpkg/build.conf` の順で上書きできる。build 環境には
`SOURCE_DATE_EPOCH`、`KBUILD_BUILD_TIMESTAMP` / `KBUILD_BUILD_USER=zignos` /
`KBUILD_BUILD_HOST=zignos-build`、`PYTHONHASHSEED=0` が渡り、レシピは
`umask 022` の wrapper 経由で実行される。

binpkg の gzip header と tar 全エントリの mtime は SOURCE_DATE_EPOCH に固定
される(所有者・モード・内容・順序はビルドのまま)。work ディレクトリは
`$ZPKG_CACHE/build/<name>-<version>[-rN][-opts]`。

### ビルドキャッシュ

既定ではディスクを優先し、成功したビルドの作業データを残さない。

```ini
# /etc/zpkg/build.conf
KEEP_WORKDIR=0   # インストール成功後に work ディレクトリを削除
BUILD_BINPKG=0   # ローカル binpkg を作らない
KEEP_SOURCES=0   # ビルドに使ったソースアーカイブを削除
```

- `KEEP_WORKDIR=1` で `$ZPKG_CACHE/build/<base>/` を残す
- `BUILD_BINPKG=1` で成功時に `$ZPKG_CACHE/binpkgs/<base>.pkg.tar.gz` を作る。
  新しいビルドが成功すると、同じパッケージの古い binpkg は削除される
- `KEEP_SOURCES=1` でダウンロードしたソースアーカイブを残す
- 新しいビルドが成功すると、同じパッケージの古い work ディレクトリも削除される
- `zpkg build` は destroot を成果物として返すため、現在の work ディレクトリは
  残す。削除は `zpkg install` の成功後
- 環境変数 `ZPKG_KEEP_WORKDIR` / `ZPKG_BUILD_BINPKG` / `ZPKG_KEEP_SOURCES`
  が `build.conf` より優先される
- 0.3.2 以前が作った work ディレクトリはパッケージ名を記録していないため、
  自動削除の対象外。`$ZPKG_CACHE/build` を手動で削除する

### ビルドログ

既定で `$ZPKG_CACHE/logs/<base>.log` に stdout/stderr を保存する。ヘッダには
package / recipe / recipe digest / epoch / sandbox / network / started /
build script が入り、失敗したビルドも残る。`BUILD_LOG=0` または
`ZPKG_BUILD_LOG=0` で無効。`zpkg log <pkg>` で表示、`-p` でパスだけ表示する。

### provenance

ビルド・インストール時に `provenance.json`(schema 1)を生成する。

- `$ZPKG_DB/<name>[@slot]/provenance.json`
- `$ZPKG_CACHE/binpkgs/<base>.build.json`

記録内容: package / recipe(repo・dir・全ファイルの digest・署名 key/generation)/
sources(URL・file・sha256・size)/ build(USE・CFLAGS・MAKEOPTS・sandbox・
network・SOURCE_DATE_EPOCH・started/finished・origin)/ toolchain
(gcc/binutils/glibc/make/bash/go/zpkg/bubblewrap)/ dependencies /
build_dependencies / environment(インストール済み全パッケージと hash)/
artifact(filename・sha256・size・manifest_sha256)/ log(path・sha256)。

```sh
zpkg provenance zlib
```

binpkg / binrepo からのインストールは、判明する範囲(origin、artifact hash、
sidecar の recipe digest、ビルド環境)だけを記録する。

### SPDX 2.3 SBOM

- `$ZPKG_DB/<name>[@slot]/sbom.json`
- `$ZPKG_CACHE/binpkgs/<base>.spdx.json`

target に artifact の SHA-256 と purl(`pkg:generic/zignos/<name>@<version>`)、
runtime 依存に `DEPENDS_ON`、makedepends に `BUILD_DEPENDENCY_OF`、toolchain に
`BUILD_TOOL_OF` を張る。system SBOM は合成 `SPDXRef-System-zignos` に全パッケージの
`CONTAINS` を持つ。ライセンスはレシピが持たないため `NOASSERTION`。

```sh
zpkg sbom zlib
zpkg sbom --system -o system.spdx.json
```

`SBOM=0` / `ZPKG_SBOM=0` で生成を無効にできる。

### 再現性検証

```sh
zpkg build --repro-check <pkg>
```

2 回ビルドし、destroot の manifest(Kind / Path / Hash / Link)を比較する。
差分は path ごとに表示して失敗し、一致すれば
`Reproducible: <pkg> (manifest matches, artifact <sha256>)` を表示する。
binpkg のバイト一致は保証せず、hash が異なる場合は注記する。

## 環境変数

| 変数 | 既定 | 内容 |
|---|---|---|
| `ZPKG_REPOS` | 同梱ツリー | レシピリポジトリ。OS のパス区切りで複数指定(Unix `:` / Windows `;`)。先頭優先 |
| `ZPKG_ROOT` | `/` | ターゲットルート |
| `ZPKG_CACHE` | `$ZPKG_ROOT/var/cache/zpkg` | ソースキャッシュ・ビルド作業領域・binpkg |
| `ZPKG_DB` | `$ZPKG_ROOT/var/lib/zpkg` | インストール済み DB |
| `ZPKG_FORCE` | なし | `1` で改変済みパッケージの remove を許可 |
| `ZPKG_NO_BINPKG` | なし | `1` でローカル/リポジトリの binpkg を無効化 |
| `ZPKG_BINREPO` | なし | binpkg リポジトリの URL/パス(`/etc/zpkg/binrepo.conf` の `BINREPO=` でも可) |
| `ZPKG_RECIPE_URL` | なし | `zpkg sync` の既定ソース(URL/パス)。`/etc/zpkg/sync.conf` の `RECIPEURL=` でも可 |
| `ZPKG_RECIPE_GIT` | `0` | `1` で既定ソースを git リポジトリとして取得(`RECIPEGIT=` でも可) |
| `ZPKG_RECIPE_BRANCH` | `main` | git ソースのブランチ(`RECIPEBRANCH=` でも可) |
| `ZPKG_RECIPE_ALLOW_UNSIGNED` | `0` | `1` で git ソースの署名なしツリーを許可(`RECIPEALLOWUNSIGNED=` でも可。署名が壊れている場合は不可) |
| `ZPKG_TRUSTED_KEYS` | `$ZPKG_ROOT/etc/zpkg/trusted.d` | 信頼する `*.pub` のディレクトリ(`security.conf` の `TRUSTED_KEYS=` でも可) |
| `ZPKG_ALLOW_UNSIGNED` | なし | `1` で署名のない index/レシピツリーを許可(開発用。壊れた署名は不可) |
| `ZPKG_ALLOW_EXPIRED` | なし | `1` で署名の期限切れだけ許可(復旧用) |
| `ZPKG_SANDBOX` | `auto` | `auto` / `require` / `off`。build の bubblewrap 隔離 |
| `ZPKG_CHANNEL` | `stable` | `stable` / `testing` / `unstable`。`make.conf` の `CHANNEL=` を1回だけ上書き |
| `ZPKG_BUILD_NET` | `1` | `0` でビルドを network namespace 内に隔離 |
| `ZPKG_BWRAP` | `bwrap` | bubblewrap の実行ファイル |
| `ZPKG_USE` / `ZPKG_CFLAGS` / `ZPKG_MAKEOPTS` | ファイル | USE とビルドフラグの上書き(空文字も「明示的に空」) |
| `ZPKG_SOURCE_DATE_EPOCH` | `946684800` | 固定ビルド時刻。標準の `SOURCE_DATE_EPOCH` も受け付ける |
| `ZPKG_BUILD_LOG` | `1` | `0` でビルドログを保存しない |
| `ZPKG_SBOM` | `1` | `0` で SPDX SBOM を生成しない |
| `ZPKG_KEEP_WORKDIR` | `0` | `1` で成功後も work ディレクトリを残す |
| `ZPKG_BUILD_BINPKG` | `0` | `1` で成功時にローカル binpkg を作る |
| `ZPKG_KEEP_SOURCES` | `0` | `1` でソースアーカイブを残す |

設定ファイル(ターゲットルート配下):

- `/etc/zpkg/use.conf` — グローバル USE フラグ
- `/etc/zpkg/package.use` — パッケージ単位の USE 上書き
- `/etc/zpkg/make.conf` — `CFLAGS=` / `MAKEOPTS=` / `CHANNEL=stable|testing|unstable`
- `/etc/zpkg/binrepo.conf` — `BINREPO=`
- `/etc/zpkg/sync.conf` — `RECIPEURL=` / `RECIPEGIT=` / `RECIPEBRANCH=` / `RECIPEALLOWUNSIGNED=`(`zpkg sync` の既定ソース)
- `/etc/zpkg/security.conf` — `TRUSTED_KEYS=` / `ALLOW_UNSIGNED=` / `ALLOW_EXPIRED=`
- `/etc/zpkg/sandbox.conf` — `SANDBOX=` / `BUILD_NET=` / `BWRAP=`
- `/etc/zpkg/build.conf` — `SOURCE_DATE_EPOCH=` / `BUILD_LOG=` / `SBOM=` / `KEEP_WORKDIR=` / `BUILD_BINPKG=` / `KEEP_SOURCES=`

## レシピ形式(ディレクトリ型・KISS 式)

```
<repo>/<pkg>/
├── version       # 1 行。必須
├── sources       # 1 行 1 URL。省略可
├── checksums     # 1 行 1 sha256。sources と同数・同順
├── depends       # 実行時依存(1 行 1 個、flag?pkg 可)
├── makedepends   # ビルド時のみの依存(flag?pkg 可)
├── postdepends   # ビルド順に入れない実行時依存(PDEPEND 相当)
├── rebuild_after # plan 内で入ったら全インストール後に再ビルドするトリガ
├── revision      # -rN。内容を変えたら上げる
├── slot          # 共存スロット(既定 0)
├── iuse          # 理解する USE フラグ
├── provides / conflicts
├── build_network # 1/0 でビルド時ネットワークを上書き(省略時はグローバル)
├── upgrade_warning # 任意。upgrade 前に表示する注意メッセージ
├── build         # bash スクリプト。必須。恒久的に shell
├── post_install  # 任意のフック
└── post_remove   # 任意のフック
```

空行と `#` コメントは無視。`build` は `bash` で実行され、`$ZPKG_DESTROOT` に
成果物を置く契約(`make DESTDIR="$ZPKG_DESTROOT" install` 等)。渡される環境:
`ZPKG_NAME` / `ZPKG_SLOT` / `ZPKG_VERSION` / `ZPKG_RECIPE_DIR` / `ZPKG_ROOT` / `ZPKG_CACHE` /
`ZPKG_DESTROOT` / `ZPKG_SRC` / `ZPKG_WORKDIR` / `ZPKG_USE` / `ZPKG_CFLAGS` /
`ZPKG_MAKEOPTS` / `ZPKG_SANDBOX` / `ZPKG_BUILD_NET`。再現性のため
`SOURCE_DATE_EPOCH` / `KBUILD_BUILD_TIMESTAMP` / `KBUILD_BUILD_USER` /
`KBUILD_BUILD_HOST` / `PYTHONHASHSEED=0` も渡す。レシピは `umask 022` で実行される。

### 複数バージョンとスロット

```
<repo>/<name>/...                         # slot 0(従来)。slot ファイルで変更可
<repo>/<name>@<slot>/...                  # ディレクトリ名で slot を固定
<repo>/<name>/versions/<variant>/...      # 同一 slot の複数バージョン
<repo>/<name>@<slot>/versions/<variant>/...
```

- `versions/` は直下に `version` が無い場合だけ候補として走査する。各 variant は
  通常のレシピ(`version` / `revision` / `build` ...)を持つ
- `@slot` と `slot` ファイルが両方あり不一致ならエラー。slot は
  `[A-Za-z0-9._+-]+` のみ
- 1 slot にインストールできるのは 1 バージョン。複数バージョンの共存は slot を
  分ける(`openssl@1.1` / `openssl@3` など)
- `@` はパッケージ名で予約。依存は `foo@14` のように slot を指定できる
- 同じパッケージキーは最初のリポジトリが勝つ(そのリポジトリの全バージョンを使う)

- `sources` の URL に `#ファイル名` を付けるとキャッシュ名を指定できる
- `.patch` / `.diff` は展開されず `$ZPKG_SRC` に置かれる
- 空白を含むパスもマニフェストに記録できる(Go 文字列クォート形式)

### 二段ビルド (postdepends / rebuild_after)

相互にビルド依存する組み合わせ(例: elogind と polkit)では、片方を通常の
`makedepends` にすると SAT のビルド順が循環します。`postdepends` は
**選択上は必要だがビルド順の辺にはしない**依存(PDEPEND 相当)、
`rebuild_after` は **同じ plan 内でそのパッケージが入ったら、全インストール後に
owner を再ビルドする**トリガです。

- 1 回目はトリガ無しでビルドし、2 回目を最終成果物とする
- 1 回目の binpkg は保存しない。最終ビルドだけを pack する
- `post_install` は 1 回目と 2 回目の両方で実行される。フックは冪等にする
- トリガは同じ plan 内のパッケージだけを対象にする
- `rebuild_after` は実行時機能の検出用。ヘッダ/ABI を変える再ビルドには使えない
  (依存パッケージのビルド順は変えないため)
- `zpkg build`(インストールしない)は二段ビルドしない。`--repro-check` も対象外
- 2 回目のビルドが失敗しても 1 回目のインストールは残る。再実行で回復する

elogind は `rebuild_after=polkit` だけを使い、`postdepends` は使わない。
polkit は Plasma 側が引くため、stage3/base に polkit を強制しない。

## 依存アトムと解決

`depends` / `makedepends` / `provides` / `conflicts` は次のアトムを書ける。

| 例 | 意味 |
|---|---|
| `foo` | 任意バージョン・任意 slot の `foo` |
| `foo@14` | slot 14 の `foo`(slot 0 は裸の `foo`) |
| `>=foo-1.2` / `<foo-2.0` / `=foo-1.2-r3` | バージョン制約(`>`, `<=`, `!=` も可) |
| `>=foo@14-1.2` | slot 14 の 1.2 以上 |
| `ssl?openssl` | `ssl` が有効なときだけ `openssl` |
| `!ssl?gnutls` | `ssl` が無効なときだけ `gnutls` |
| `foo[ssl]` / `foo[-ssl]` | 依存先の `ssl` が有効 / 無効であること |
| `foo[ssl?]` | 依存先が `ssl` を知っている場合だけ有効であること |
| `ssl?foo[ssl,-zlib]` | 条件と USE 制約の組み合わせ |

- バージョン制約は演算子付きで書く。`foo-1.2` はパッケージ名として扱う
  (名前に `-` と数字を含むパッケージがあるため)
- `provides` は `virtual/mailer` または `virtual/mailer-1.2`。バージョン省略時は
  提供側パッケージのバージョンを使う。provides は slot を持てない
- `conflicts` はバージョン制約・virtual 名も書ける。選択済みパッケージと
  インストール済みパッケージの両方に対して検査する
- 条件フラグは依存元レシピの `iuse` に存在する必要がある
- リゾルバは **CDCL SAT ソルバー**(`internal/sat`)で候補を選ぶ:
  - 全レシピ候補(複数バージョン/slot)と、レシピが消えたインストール済み
    パッケージを同じ候補宇宙で扱う
  - target / depends / makedepends / conflicts / provides / 条件依存 /
    USE 制約 / slot を制約として符号化する
  - 同じ `name@slot` の候補は高々 1 つ。異なる slot は共存できる
  - インストール済みパッケージとの conflict は、その slot の別候補へ置換すれば
    解消できる場合、置換候補を選ぶ(実際に置換されるのは version または
    依存/provides/conflicts メタデータが変わるとき)
  - `PreferInstalled`(install/depends の既定)はインストール済み版を優先、
    `PreferNewest`(upgrade/check)は最新版を優先する。複数候補がある slot だけ
    lexicographic に追加求解して選好を強化する
  - 依存が循環する場合は、循環した候補集合を禁止する節を追加して別解を探す
  - 解けない場合は target の unsat core を最小化し、満たせない依存や
    conflict を表示する
- `zpkg install virtual/foo` は provider を選び、provider を world に記録する
- `zpkg depends -r <pkg>` はインストール済みの逆依存を表示する。
  `zpkg remove` は逆依存があると停止し、`-f` で強制できる
- `zpkg remove pkg@slot` はその slot だけ削除する。slot を書かない場合は全 slot
- `zpkg install` は依存も選択版に合わせて更新し得る(バージョン制約を満たすため)。
  既に同じ版・同じメタデータで入っている依存はスキップする

## 実装済みの機能

- 依存解決: CDCL SAT による候補選択(複数バージョン/スロット、バージョン制約、
  provides、conflicts、条件依存、USE/VIDEO_CARDS 制約、インストール済み
  パッケージとの置換)。依存が先のトポロジカルソート、循環は別候補を探索
- USE フラグ: `use.conf` / `package.use` / 環境変数、`iuse` による条件付き依存
  (`flag?pkg` / `!flag?pkg`)の検証、実効 USE の binpkg キーへの反映
- binpkg: ローカルキャッシュ(`binpkgs/`)とリポジトリ(`ZPKG_BINREPO` + `mkindex`)。
  一致条件は name / arch / version+revision / 実効 USE ハッシュ
- 署名: Ed25519 の detached signature。binrepo の `index.json` とレシピツリーの
  `recipes.manifest` を署名し、trusted key(`/etc/zpkg/trusted.d`)、
  ロールバック対策(`generation` + `.security.json`)、期限(`expires`)を検証する。
  インストール済みメタデータに origin / 署名鍵 / generation を記録
- ビルド隔離: bubblewrap による読み取り専用 root、書き込み可能な work のみ、
  PID/IPC/UTS namespace、capability 制限、環境変数 allowlist、任意の
  network namespace 分離。`auto` / `require` / `off` と `--no-sandbox`。
  build env の fingerprint を `meta.json` に記録
- 再現可能ビルド: `SOURCE_DATE_EPOCH`(既定 2000-01-01)と KBUILD 変数、
  `umask 022`、binpkg の tar/gzip mtime 正規化、work dir のパッケージ単位化、
  ビルドログ(`$ZPKG_CACHE/logs/`)、`provenance.json`、SPDX 2.3 SBOM、
  `--repro-check`(2 回ビルドの manifest 比較)
- slots: `name@slot` レコード。別スロットとのファイル重複はエラー。
  binpkg キャッシュと binrepo のキーにも slot を含む(slot 0 は従来の名前)
- world / upgrade: 明示インストール集合の追跡、`--newuse`、upgrade 時の
  不要ファイル削除(内容一致時のみ、ロールバック可能)
- リリースチャンネル: `stable` / `testing` / `unstable` の選択
  (`make.conf` / `ZPKG_CHANNEL` / `--channel`)。`zpkg channel` で切替。
  upgrade 前に変更一覧・依存差分・警告・孤立パッケージを表示し、
  全ビルド成功後にインストール。`--prune`、`--allow-downgrade`、
  更新後の整合性チェック(`--verify` で全ファイル照合)に対応
- トランザクション: `.txn/journal.json`(ヘッダ)+ `.txn/journal.log`
  (追記専用イベント、fsync 付き)。失敗時はその場でロールバック、
  クラッシュ時は次回操作または `zpkg recover` で修復
- オーバーレイ: `zpkg overlay add/list/sync/remove`。git / tarball / ディレクトリ
  から取得し、公式ツリーより先に検索する。`overlay.conf` のカテゴリと
  チャンネル、優先度、署名検証とロールバック対策、来歴への記録に対応
- バージョン更新: `zpkg bump`。`update.conf`(github / kernel / url / self)を
  優先し、無いレシピは version/sources から github / url を自動推論する。
  `--check` は読み取り専用、`--apply` は新しいソースの取得と
  レシピ検証後に version/sources/checksums/build/revision を更新する。
  `--build` の失敗時は全ファイルをロールバックし、`--commit` / `--pr` は
  レビュー用ブランチを作る
- 出力: 事前プラン(USE + Total)と `>>> Building` / `>>> Installing (i of n)` /
  `>>> Installed` のフェーズ行。端末のときだけ緑(`NO_COLOR` / `TERM=dumb` で無効)

## 既知の制限

- 1 slot に同時にインストールできるのは 1 バージョン。複数バージョンを同時に
  使うには slot を分ける
- 選好はソフト制約。複数候補がある slot は lexicographic に強化するが、
  全体最適(MaxSAT)ではない
- 依存の循環は CNF で表現せず、モデル後に循環した候補集合を禁止して再求解する
  (最大 20 回)。それでも解けなければエラー
- `versions/` レイアウトは直下に `version` が無い場合だけ使う。`versions/` の
  直下はすべて variant ディレクトリで、それぞれ `version` を持つ必要がある
- `@` はパッケージ名で予約された。従来 `@` を含むディレクトリ名は slot として
  解釈される
- 公式 ZIGNOS MENU は未署名。公式名の `overlay add zignos-menu` は
  `ALLOW_UNSIGNED=1` を記録して受け入れる(署名が付き次第そちらを検証する)
- `bump` の自動検出は全レシピを対象にする。`update.conf` が無ければ
  version/sources から推論し、推論できないレシピは `manual` になる。
  上流の署名検証は行わず、取得したソースの SHA-256 を記録する。
  依存関係の変化は検出しない
- オーバーレイを削除したパッケージは installed-only として残るが、レシピが
  戻るまで再ビルドできない
- 公開 binpkg リポジトリの運用・鍵配布は未整備(署名の仕組みと `keys/` 出力は実装済み)
- 鍵失効リスト(CRL)は未対応。`key remove` によるローテーションで運用する
- GPG/OpenPGP は未対応。署名 envelope の `algorithm` を拡張して将来追加する
- Secure Boot(GRUB/kernel の署名)は別問題で未対応
- 取得は http/https のみ(署名検証は http でも行うが、https を推奨)
- ビルド隔離は bubblewrap のみ。`post_install` / `post_remove` フック、
  ソース tarball の展開、CPU/メモリ/ディスクの resource limit は対象外
- サンドボックス内に見えるのはインストール済みシステム全体(読み取り専用)。
  makedepends だけの最小ビルドルートは未実装
- `--repro-check` は destroot manifest の比較で、tar のバイト一致・所有者・
  mtime は保証しない。上流が時刻・ホスト名・パスを埋め込むビルドは
  SOURCE_DATE_EPOCH だけでは一致しないことがある
- SBOM のライセンス / copyright はレシピに情報がないため `NOASSERTION`
- ビルドログは cache 配下なので、cache を消すと失われる
- upgrade はセット全体を1トランザクションでは扱わない。新規依存を先に
  インストールし、アップグレード対象はビルド全成功後にインストールする。
  失敗時はパッケージ単位でロールバックする。再実行で再開、クラッシュは
  `zpkg recover` で復旧する
- チャンネル間で version+revision が同じパッケージは upgrade で再インストール
  されない(内容を変えたら revision を上げる。強制は `install -f`)
- 孤立パッケージの検出は slot 単位。複数 slot を持つパッケージでも、不要に
  なった slot だけを `--prune` の対象にできる
- 素の `chroot` では bwrap の `pivot_root` が使えないため、`auto` は警告して
  直接ビルドにフォールバックする。stage3 では `zignos-enter.sh` を使う
