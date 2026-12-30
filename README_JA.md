[English](./README.md) · [简体中文](./README_ZH.md) · [繁體中文](./README_ZH_HANT.md) · [한국어](./README_KO.md) · 日本語 · [Русский](./README_RU.md) · [Français](./README_FR.md)

<div align="center">

<img src="Resources/AppIcon.png" alt="Quosparr logo" width="128" height="128">

# Quosparr

<sub><i>名前は <b>Quo</b>ta（クォータ）+ <b>Sparr</b>ow（スズメ）から</i></sub>

メニューバーにとまる小さなスズメが、Codex、Claude、Gemini、Grok のクォータを見守ります。

Quosparr は macOS、Windows、Linux 向けのネイティブなメニューバー / システムトレイアプリです。Codex、Claude、Gemini（Google Antigravity）、Grok のサブスクリプションクォータ、reset credits、API 換算コスト、ローカルセッションを表示し、プロバイダーごとに独立したアカウント管理を備えています。4 社のグローバル Skill、MCP サーバー、ローカルセッションもまとめて管理できます。

</div>

## ハイライト

**Codex**

- 5 時間、週間、追加のクォータウィンドウの残りに加え、現在のアカウント、サブスクリプション階層、有効期限を表示します。
- reset credits の数、状態、有効期限を表示します。
- 公式の週次使用率と日次 Credits から今週の枠を推定し、過去の週と比較して枠の引き下げを見つけやすくします。
- Codex リセット更新: 今日 Codex のレート制限がリセットされたかを確認でき、専用の更新間隔を設定できます（データは [Did Codex Reset](https://didcodexreset.com) から取得）。
- プロバイダーアカウント: ブラウザでのサインイン、ローカル `auth.json` の取り込み、token / JSON の貼り付け（`/auth/session` を含む）、ファイルの取り込み、API キーの追加に対応します。確認後に `~/.codex/auth.json` を原子的に書き込んで切り替えます。
- API アカウント: Base URL + API キー（Base URL が空なら公式 OpenAI API）で、サイトからモデル一覧を取得して選べます。切り替え時に `auth.json` と `config.toml` の `quosparr` プロバイダーを書き込み（事前にバックアップ）、new-api 系や OpenAI 互換の中継サイト、DeepSeek 公式 API の残高をアカウント一覧、パネル、ステータスバー、フローティングウィンドウ、ウィジェットに表示します。 `config.toml` で既に中継サイトを選んでいるキーログインは、そのサイトとモデルで自動的に取り込みます。 使用中のアカウントを編集するとキーを差し替えられ（空欄で維持）、設定ファイルをすぐ書き換えるか確認します。書き換えた後は Codex を再起動してください。
- 最近のセッション、プロジェクト、状態を表示し、ローカルのセッションインデックスを修復できます。

**Claude**

- Claude のサブスクリプション使用量として、5 時間枠、7 日枠、モデル別の週次枠、追加使用量を表示します。この値は公開された課金 API ではありません。
- Claude Code のローカルセッションログから token 使用量、API 換算コスト（`anthropic-builtin-2026-10-14`）、最近のセッション、出力速度を集計します。同じ応答は一度だけ数えます。未知のモデルに正確な費用は出しません。ログに先頭 token の時刻がないため、その列は「—」で、速度は端から端までの時間で計算します。
- サブスクリプションアカウントは CLI を先に実行せずブラウザでログインでき、現在のログイン、資格情報の貼り付け、ファイルからの取り込みも使えます。ブラウザログインはキャンセルとコールバックの貼り付けに対応し、アカウントライブラリにだけ追加します。Claude Code で使うには明示的に切り替えてください。Quosparr は現在のアカウントを更新しません。期限切れなら `claude` を一度実行します。他の管理アカウントはライブラリのコピーだけを更新します。
- macOS では公式資格情報はキーチェーンにあり、`/usr/bin/security` で読み書きします。Windows と Linux では `<config>/.credentials.json` です。切り替えは `claudeAiOauth` だけを置き換え、MCP トークンは残し、`.claude.json` の `oauthAccount` だけを更新します。実行中の Claude Code は終了せず、以前のログインを書き戻すことがあるため、切り替え前に警告します。
- API アカウント: Base URL + API キーで、サイトからモデル一覧を取得して Opus / Sonnet / Haiku / Fable のモデルを個別に割り当てられます。切り替え時は `ANTHROPIC_BASE_URL`、`ANTHROPIC_AUTH_TOKEN` と割り当てだけを `settings.json` に書き込み（事前にバックアップ）、サブスクリプションのログインはそのままです。サブスクリプションアカウントに戻すとこれらのキーを削除します。中継サイトの残高は Claude の使用量を表示するすべての場所に出ます。 `settings.json` に既に設定された中継構成は自動で取り込みます。 使用中のアカウントを編集するとキーを差し替えられ（空欄で維持）、`settings.json` をすぐ書き換えるか確認します。書き換えた後は Claude Code を再起動してください。

- **Claude Desktop のサブスクリプション**：両方のアカウント一覧から紐付けできます、初回は表示されたアカウントと組織に手動でログインして Quosparr で明示的に確認します、毎回作業を保存し、Desktop を終了してログイン・設定・ローカル状態を含む構成全体を保存・復元することへの同意が必要です、完了またはキャンセルで以前の構成に戻ります、連動切り替えは既定でオフで、現在の CLI アカウントも紐付け済み Desktop を単独で開けます、CLI と Desktop の結果は別々に表示し、起動成功は本人確認を意味しません。
- Desktop のネイティブ暗号化ログインを含むプロファイルは `~/.quosparr/claude-desktop` に非公開保存します、Windows は現在のユーザーだけの protected ACL を使用します、公式データパスを保持し、Quosparr は復号せずアカウントのエクスポートにも含めません、元の構成はアカウントを取り込まず別に保持し、ブラウザや他アプリのデータは読みません、プロファイルと Desktop データは同一ボリュームが必要で、中断後は明示的に復元できます、API アカウントは対象外で、macOS・Windows・Linux の実機および Desktop バージョン互換性の検証は未完了です。

**Gemini**

- Google Antigravity が返すクォータの残量とリセット時刻、および取得できる場合はサブスクリプションのティアを表示します。「設定 › プロバイダーアカウント › Gemini」の自動取得は、全体の更新間隔に従って現在のアカウントを更新します。手動更新はその間隔を待たずに実行できます。公式の `agy` CLI がインストールされている場合はログイン中のアカウントのみ更新され、一括更新でも他のアカウントは前回の値を保持します。CLI がない場合は、資格情報を使った直接取得を明示的に有効にすると、管理対象のアカウントを個別または一括で更新できます。この機能を使うと Google がアカウントにフラグを付ける場合があります。
- ブラウザでの Google ログイン、現在のログインの取り込み、資格情報 JSON の貼り付け、アカウントファイルの取り込みに対応します。現在のログインは自動で追加され、別名、並べ替え、書き出しも行えます。ブラウザでログインするとアカウントがライブラリに追加され、ライブラリが空で Antigravity に未ログインの場合に限り、現在のアカウントに設定されます。切り替えを確認すると Antigravity のログインが更新されます。macOS では実行中の Antigravity デスクトップ App を切り替え時に再起動でき、Windows と Linux の App や実行中の `agy` は自分で起動し直す必要があります。
- App、`agy`、T3 Code などの ACP クライアントのローカルセッションから token 使用量、API 換算コスト、ヒートマップ、最近のセッション、速度分析を表示します。コストは models.dev の価格で見積もり、Gemini モデルは Google、Antigravity 内の Claude モデルは Anthropic の価格を使います。内蔵の価格表はないため、価格カタログの同期後にコストが表示され、未知のモデルに正確な費用は出しません。

**Grok**

- 公式 CLI の chat-proxy 課金 API から、含まれるクォータ、Build / Imagine / Chat の内訳、週 / 月の周期、プリペイド残高、オンデマンド使用量を表示します。
- 複数の OAuth / SuperGrok アカウントに対応し、隔離されたサインイン、現在のログインの取り込み、資格情報の貼り付け、更新、エイリアス、並べ替え、明示的な切り替えができます。
- ローカルの Grok CLI ログから最近のセッションを表示します。

**すべてのプロバイダー共通**

- 設定の「モデル価格」は「詳細設定」の直前で同じグループに配置；models.dev の公開カタログを既定で1時間ごとに自動同期し、無効化や15分〜7日のプリセット・カスタム間隔に対応、変更は即時保存し、自動同期が無効でも手動同期できます
- モデル価格は100万トークンあたりUSDの参考料金で、画像・動画など全モダリティの料金は対象外；検証済みのコンテキスト段階、キャッシュ書込TTL、Fast、地域料金を保持するため、カタログ参考値と適用値が異なる場合があり、詳細に出典とバージョンを表示、以下の日付付き内蔵表はオフラインの基準として保持します；OpenAI、Anthropic、Google、xAI の元のプロバイダーIDに属する項目と内蔵料金だけを固定の Codex / Claude / Gemini / Grok タブで表示し、初期は Codex、他社への切替はありません；第三者中継や他社の同名モデルは除外し、models.dev は集約公開カタログであり各社の公式リアルタイムAPIではありません；タブ右の同期設定ボタンからネイティブダイアログを開き、自動同期、間隔、詳細状態は全プロバイダー共通で即時保存、ダイアログを閉じても同期は継続します。Google には内蔵の価格表がないため、Gemini タブと Gemini のセッションコストは同期済みカタログに依存し、Antigravity の Claude モデルには Anthropic の項目を使います
- API換算コストは過去のローカル使用量を現在の料金で再推定；合計、日別、プロジェクト、モデル、セッションの一部費用を明示し、不足する料金・ルールを全件表示、価格不明は —、明示的な無料は $0 とし、サブスクリプション枠と reset credits の意味は維持します
- 料金同期は保存済みのプロキシ設定で公開カタログを取得するだけで、セッションログを送信しません；オフラインでは内蔵料金と最後に保存成功したカタログを使い、同期エラーを表示します
- 常時表示の `Codex | Claude | Gemini | Grok` タブがあります。macOS の設定「メニューバー項目」では、クォータバー、カウントダウン、バッテリー（横または縦）、クォータリング（値をリング内に表示可能）、進捗テキストの 5 つのスタイルをプレビューできます。メニューバーはメインパネルに従うか、4 つのプロバイダーのうち任意のものを個別に表示し、クォータバー・カウントダウン・バッテリーでは 2 つのプロバイダーを 1 項目に上下に重ねることもできます。保存済みの「Codex + Grok」はその組のままです。
- 任意で表示できる最前面のデスクトップフローティングウィンドウは、最大 4 つのプロバイダーの残り使用量をカプセル、カード、リング、バッテリーの 4 スタイルで表示します。クリックでメインパネルを開き、ドラッグで移動し、右クリックでその他のオプションを表示します。不透明度、位置の固定、フルスクリーンアプリの上に表示するかを設定できます。
- 今日、現在のサイクル、前のサイクル、今月、またはカスタム範囲の API 換算コストと token 使用量を表示します。
- 年初来の token 使用量チャートを、ヒートマップ、折れ線、棒グラフ（日次 / 週次 / 累計）で表示します。
- Skills ページでは各プロバイダーのグローバル skill について、出どころ、CLI に読み込まれるか、ほかのどの CLI と共有しているかを表示します。検索、`SKILL.md` の閲覧、フォルダを開く、CLI 自身の設定でのオン / オフ（書き込み前にバックアップ）、ほかの CLI へのコピーや移動（同名の skill は上書きしません）、Quosparr の Skill ゴミ箱への移動、リンク切れ、入れ子のフォルダ、名前の重複の診断ができ、多くはワンクリックで修復でき、複数の skill を選んでまとめて削除・修復することもできます。いずれもリスクを示して確認を取ってから実行します。設定の「Skill 管理」はプロバイダーごとのタブで状態や種類を絞り込め、詳細ページにインストール元、ファイル、frontmatter、GitHub リポジトリやホームページへのリンクを表示し、ゴミ箱では削除した skill を復元するかシステムのゴミ箱へ移せます。設定の「Skill 管理」では、公開 GitHub リポジトリ（URL または `owner/repo`）、ローカルフォルダ、zip から skill を追加することもできます。深い階層にある skill フォルダも探し、バージョン管理、ビルド成果物、システムファイルは取り込まず、インストールする skill と対象の CLI または共有フォルダ `~/.agents/skills` を選べます。同名のフォルダは上書きしません。GitHub から追加した skill は出どころを記録して更新を確認でき、更新するとリポジトリの最新版に置き換え、古い版は Skill ゴミ箱へ移します。Gemini の skill は `~/.gemini/config/skills` と Antigravity App・`agy` のほかのユーザー skill フォルダー、およびそれぞれの内蔵・プラグイン skill から読み取ります。Antigravity には skill ごとのスイッチがないため、Gemini の skill は状態だけを表示して有効 / 無効は切り替えず、ユーザー skill は Skill ゴミ箱へ移すか、ほかの CLI へコピー・移動できます。
- 設定の「セッション管理」では、プロバイダーごとにローカルのすべてのセッションを一覧できます。タイトル、プロジェクト、ID で検索し、プロジェクトと期間で絞り込めます。詳細ページにはモデル、トークンの内訳、API 換算コスト、関連ファイル、会話のプレビューを表示します。選んだセッションは確認後に 1 件ずつシステムのゴミ箱へ移し、完全には削除しません。公式のインデックスやデータベースはそのままで、派生統計は残ったログから再計算します。例外として Gemini のセッションは Antigravity App と `agy` を終了してからでないと削除できず、Quosparr は先にセッションインデックスのデータベースをバックアップし、セッションファイルをシステムのゴミ箱へ移してから、そのインデックスから該当項目を削除します。T3 Code などの ACP クライアントのセッションは読み取り専用で表示され、削除はそのクライアントで行います。Gemini のセッションには詳細ページはまだありません。
- 設定の「MCP 管理」では、プロバイダーごとにユーザーレベルのグローバル MCP サーバー（Codex と Grok は `config.toml`、Claude は `.claude.json`、Gemini は Antigravity App と `agy` が共有する `~/.gemini/config/mcp_config.json`）を一覧できます。コマンド、サイト、構造は秘匿化した要約だけを表示し、env や headers の値は表示せず、追加時にツールのプレビューを求めない限りサーバーへの接続や起動も行いません。フォームまたは貼り付けた JSON から 1 つ以上の CLI にサーバーを追加でき、同名のサーバーは変更せず、Gemini は stdio と HTTP のサーバーだけを受け付けます。複数選んでまとめて削除でき、追加や削除の前に `~/.quosparr/backups` へバックアップし、ほかの設定は保持します。変更は該当する CLI を再起動すると反映されます。Codex、Gemini、Grok のサーバーには有効 / 無効スイッチもあり、同じく先にバックアップしてから保存します。Codex は項目の `enabled`、Gemini は項目の `disabled` を書き、Grok は公式 CLI と同じく `disabled_mcp_servers` も更新します。Claude Code は MCP の有効・無効をプロジェクトごとに記録するため、Claude のサーバーにはスイッチがありません。プロジェクト、プラグイン、企業管理の MCP は表示しません。
- ライト、ダーク、システムの外観に対応し、言語は English、简体中文、繁體中文、한국어、日本語、Русский、Français から選べます。
- アップデート機能を内蔵し、macOS 14+ ではデスクトップウィジェットも利用できます。

## スクリーンショット

<table>
  <tr>
    <th colspan="2">メインパネル</th>
    <th colspan="4">プロバイダーアカウント</th>
  </tr>
  <tr>
    <td colspan="2" rowspan="3" align="center" valign="top"><img src="docs/images/panel-en.webp?v1" alt="Quosparr メインパネル" width="270"></td>
    <td colspan="4" align="center" valign="top"><img src="docs/images/accounts.webp?v1" alt="Quosparr プロバイダーアカウント" width="500"></td>
  </tr>
  <tr>
    <th colspan="4">メニューバー項目</th>
  </tr>
  <tr>
    <td colspan="4" align="center" valign="top"><img src="docs/images/menubar.webp?v1" alt="Quosparr メニューバー項目" width="500"></td>
  </tr>
  <tr>
    <th colspan="3">フローティングウインドウ</th>
    <th colspan="3">モデル価格</th>
  </tr>
  <tr>
    <td colspan="3" align="center" valign="top"><img src="docs/images/floating.webp?v1" alt="Quosparr フローティングウインドウ" width="385"></td>
    <td colspan="3" align="center" valign="top"><img src="docs/images/pricing.webp?v1" alt="Quosparr モデル価格" width="385"></td>
  </tr>
  <tr>
    <th colspan="2">セッション管理</th>
    <th colspan="2">Skill管理</th>
    <th colspan="2">MCP 管理</th>
  </tr>
  <tr>
    <td colspan="2" align="center" valign="top"><img src="docs/images/sessions.webp?v1" alt="Quosparr セッション管理" width="250"></td>
    <td colspan="2" align="center" valign="top"><img src="docs/images/skills.webp?v1" alt="Quosparr Skill管理" width="250"></td>
    <td colspan="2" align="center" valign="top"><img src="docs/images/mcp.webp?v1" alt="Quosparr MCP 管理" width="250"></td>
  </tr>
</table>

スクリーンショットは macOS 上の v1 の画面です。

## インストール

[GitHub Releases](https://github.com/Licoy/Quosparr/releases) からダウンロードし、お使いの OS と CPU に合うパッケージを選んでください。

| システム | パッケージ | インストール方法 |
| --- | --- | --- |
| macOS 12+（Apple Silicon / Intel） | `Quosparr-macos-arm64.dmg` / `Quosparr-macos-x86_64.dmg`、または同名の `.zip` | `Quosparr.app` を `Applications` にドラッグします |
| Windows 10 / 11（amd64 / arm64） | `Quosparr.Setup.<version>.<arch>.exe` | `%LOCALAPPDATA%\Programs\Quosparr` にユーザー単位でインストールします。管理者権限は不要です |
| Linux（amd64 / arm64） | `quosparr-<version>-linux-<arch>.tar.gz` と `install.sh`、または `quosparr_<version>_<arch>.deb` | tar.gz と同じ場所で `sh install.sh` を実行して `~/.local` にインストールするか、パッケージマネージャーで deb をインストールします |

各パッケージには対応するアーキテクチャ向けの SQLite ランタイムが同梱されているため、初回起動時に何かをダウンロードすることはありません。初回起動時、Quosparr はログイン時の起動を既定で有効にします。変更するには **コントロールパネル → 一般 → ログイン時に起動** を使います。

Homebrew でのインストールはまだ提供されていません。当面は DMG または ZIP を使用してください。

以前 CodexRunway を使っていた場合は、[アップグレードガイド](docs/upgrade-from-codexrunway_JA.md)を参照してください。

### Linux の要件

Linux には GTK3、AppIndicator、トレイに対応したデスクトップ、およびプロキシ資格情報を保存するための動作する Secret Service セッション（GNOME Keyring や KWallet など）が必要です。deb はこれらの依存関係を宣言しており、パッケージマネージャー経由で更新されます。

## 動作要件

- この端末に Codex がインストールされ、使用されていることを推奨します。Codex のデータは `CODEX_HOME`（既定は `~/.codex`、Windows では `%USERPROFILE%\.codex`）から読み込まれます。
- サポートされるのは `file` 資格情報ストアのみです（Codex の `config.toml` で `cli_auth_credentials_store` が未設定の場合の既定）。`keyring`、`auto`、`ephemeral` は非対応として報告され、アカウントの取り込みと切り替えができなくなります。
- Claude パネルは `CLAUDE_CONFIG_DIR`、未設定なら `~/.claude` の Claude Code 設定を読みます。サブスクリプション使用量には Claude.ai ログインが必要で、API キーやゲートウェイでは取得できません。ブラウザログインは CLI のインストールや事前実行が不要で、明示的に切り替えるまではライブラリだけに保存します。既存の CLI ログインは自動で追加され、資格情報 JSON の貼り付けやファイルからの取り込みも可能です。実際のブラウザ認証と切り替えは、隔離アカウントでの受け入れ確認が必要です。
- Gemini パネルには、新しい Google Antigravity デスクトップ App または `agy` CLI のインストールとログインが必要です。2.0 未満の旧 Antigravity と Gemini CLI には対応しません。ローカルデータは `~/.gemini` から読みます。Quosparr は統合ログイン（Unified Login）を含む現在のセッションに従い、公式の資格情報に含まれるメールアドレスからローカルでアカウントを識別できます。システムの資格情報ストアには macOS キーチェーン、Windows 資格情報マネージャー、Linux Secret Service を使います。実際のブラウザ認証、切り替え、クライアントの再起動は、隔離アカウントでの受け入れ確認が必要です。
- Grok パネルには[公式 Grok CLI](https://docs.x.ai/build/overview) が必要です。

  ```bash
  curl -fsSL https://x.ai/cli/install.sh | bash
  ```

- Grok のアカウントとクォータは、OAuth / SuperGrok と互換のレガシーセッションのみに対応します。`grok login --oauth` を実行するか、アプリ内でサインインするか、現在のログインを取り込むか、資格情報 JSON を貼り付けてください。API キーのみのログインは管理アカウントとして追加されません。`GROK_HOME` が設定されていればそれを使い、設定されていなければ `~/.grok` を使います。

## デスクトップウィジェット

ウィジェットには macOS 14 以降が必要で、Windows と Linux には用意されていません。クォータ概要、token 推移、主要指標、Codex リセット更新の 4 種類があります。各ウィジェットは「ウィジェットを編集」で Codex、Claude、Gemini、Grok、または一組（Codex + Claude、Codex + Gemini、Codex + Grok、Claude + Gemini、Gemini + Grok、Grok + Claude）を選べます。すでに Codex + Grok のウィジェットはその組のままです。タップすると対応するページが開きます。

スナップショットは `~/.quosparr/widget-snapshot.json` にあり、権限は `0600` で、秘密情報を含まない派生データのみを保持します。メールアドレス、アカウント ID、token、認証 JSON、イベントの原文は含まれません。書き込むのはメインアプリだけで、ウィジェットは読み取りのみです。

## ネットワークプロキシ

**コントロールパネル → 一般 → ネットワーク** で、**システム設定に従う**、HTTP、SOCKS5 のいずれかを選択します。カスタムプロキシではユーザー名とパスワードを指定できます。この設定は、アプリが発行する Codex、Claude、Gemini、Grok のリクエスト、CLI 操作、公開ステータスと価格のフィード、ソフトウェアアップデートに適用されます。システムのプロキシは変更されず、ブラウザのサインインページや実行中の外部 CLI はそれぞれの設定をそのまま使います。

変更は **プロキシ設定を保存** したあとにのみ反映されます。**接続をテスト** は、現在の下書きを使ってテストサイト（既定は `https://github.com`、変更可能）にアクセスするだけで、アカウント資格情報は送信せず、下書きも保存しません。プロキシのパスワードは macOS キーチェーン、Windows 資格情報マネージャー、Linux Secret Service に保存されます。設定が無効な場合、資格情報が利用できない場合、カスタムプロキシが失敗した場合でも、直接接続にフォールバックすることはありません。

## プライバシー

- Quosparr は独自のデータを `~/.quosparr` に保存し、アプリのキャッシュを `~/.codex` に書き込みません。既定で保存されるのは、秘密情報を含まない派生データのみです。
- プロバイダーアカウントの資格情報と上記の明示確認済み Desktop プロファイルは管理された例外です、資格情報は`~/.quosparr/accounts/<id>/auth.json` に保存されます（ディレクトリは `0700`、ファイルは `0600`、原子的に書き込み。Windows では現在のユーザーのみがアクセスできる ACL を使用）。アカウントインデックスには token は含まれません。
- 公式の `~/.codex/auth.json` に書き込まれるのは、OAuth のリフレッシュ時か、アカウント切り替えを確認したときだけです。現在のアカウント以外をリフレッシュした場合は、ライブラリ内のコピーだけが更新されます。
- Claude の資格情報は、macOS では `/usr/bin/security` でキーチェーンを読み、Windows と Linux では `<config>/.credentials.json` を読みます。管理コピーは `~/.quosparr/accounts/claude-<stable-id>/auth.json` にあり、`claudeAiOauth` だけを含みます。索引 `claude-index.json` にトークンはありません。切り替えは MCP トークンを残し、`.claude.json` の `oauthAccount` だけを置き換えます。Quosparr は現在のアカウントを更新しません。
- API アカウントのキーは管理コピー（`~/.quosparr/accounts/<id>/auth.json` または `claude-api-<id>/auth.json`）にのみ保存され、インデックスには Base URL、モデル、残高キャッシュだけが残ります。残高とモデルの取得は入力したサイトにのみ、プロキシ設定に従って送られます。変更する `config.toml` と `settings.json` は先に `~/.quosparr/backups` にバックアップされ、`settings.json` への初回書き込みではキーが名前順に並び替えられます。
- Gemini では、現在のセッションに対応するシステムの資格情報（`antigravity-unified` または `antigravity`）を先に確認し、次に `~/.gemini` 内の同じモードのファイルを調べます。macOS では秘密情報を標準入力でのみ `/usr/bin/security` に渡します。管理コピーは `~/.quosparr/accounts/gemini-<stable-id>/credential.json` にあり、索引 `gemini-index.json` にトークンはありません。アカウントの切り替え、現在のトークンの更新、現在の資格情報の再貼り付け時に、該当するシステムの項目と既存のミラーファイルを更新します。ライブラリが空で Antigravity に未ログインなら、最初のブラウザログインや資格情報の貼り付け時も同様です。統合ログインでファイルのみに保存する場合は、既存の `agy` 資格情報ファイルだけを使います。ファイルがなければ書き込みは失敗し、現在のアカウントは変わりません。書き込みごとに読み戻して確認し、失敗時は以前のログインの復元を試みます。Antigravity や `agy` の実行中に切り替えるときは先に確認します。
- Grok の資格情報は `$GROK_HOME/auth.json` から読み込まれ、管理コピーは `~/.quosparr/accounts/grok-<stable-id>/auth.json` にあります。Grok の切り替えでは OAuth / 互換レガシーのスコープだけが置き換えられ、API キーと未知のスコープは残ります。保証されるのは新しいセッションのみで、実行中の Grok プロセスは終了されず、以前のアカウントを書き戻す可能性があるため、切り替え前にアプリが警告を表示します。
- セッションの修復が対象とするのは `session_index.jsonl` だけで、書き込み前にバックアップを作成します。セッションログをシステムのゴミ箱へ移すのは「セッション管理」で選択して確認したときだけで、移す前にファイルが変わっていないか 1 件ずつ再確認します。完全に削除することはなく、公式のインデックスやデータベースも書き換えません。例外として Gemini のセッションを削除するときは、変更するセッションインデックスのデータベースを先にバックアップし、ファイルがすべて移動したセッションの項目だけを削除します。それ以外ではこれらのデータベースを非公開の一時コピーからのみ読みます。
- Skill と MCP のオン / オフ、修復、削除は確認を取ってから実行します。設定ファイルは書き込み前に `~/.quosparr/backups` へバックアップし、削除した skill はまず復元できる Quosparr の Skill ゴミ箱へ移します。MCP の一覧にキーや env、headers の値は表示しません。
- skill の追加では、まず取り込み元のファイル一覧を確認し、skill のフォルダだけをメモリに読み込んでから、確認後に書き込みます。大きなリポジトリでもダウンロード時間が増えるだけでメモリは増えず、含まれるスクリプトは実行しません。GitHub からの取得はプロキシ設定に従い HTTPS で GitHub にのみ接続します。追加した skill の出どころ（リポジトリ、ref、コミット、リポジトリ内のフォルダ、またはローカルパス）は `~/.quosparr/skill-sources.json`（`0600`）に記録し、秘密情報は含みません。
- API 換算コストはローカルのセッションログから計算されます。セッションの内容はアップロードされません。
- token や API キーが、ログ、セルフチェックの出力、issue テンプレートに書き込まれることはありません。
- Codex リセット更新とアップデートの確認は公開データのみを取得し、アカウント、token、セッションの内容は送信されません。

## データソース

- **Codex のクォータ / reset credits / サブスクリプションの有効期限 / 公式使用量**: ローカルの資格情報を使って、公式の ChatGPT / Codex バックエンド API から取得します。公式の使用量は現在のアカウントに属し、遅延や改訂が生じることがあります。
- **週次クォータの推定**: 非公式で、週次使用率と日次 Credits から外挿します（1000 Credits ≈ $40、バージョン `credits-usd-2026-08-26`）。`quota-estimate-history.json` には、派生した Credits と使用率のみが保存されます。
- **Codex の API 換算コスト**: ローカルのセッションログを、組み込みの価格表 `openai-builtin-2026-09-27` で計算します。対応する現在の料金は models.dev から取得し、検証済みの内蔵ルールを保持します。未知のモデルは正確なコストとして報告されません。
- **Claude のサブスクリプション使用量**: 文書化されていない OAuth usage エンドポイントで、現在の Claude サブスクリプションだけを表します。公式の課金 API とは書きません。ブラウザの Cookie や Console の API 請求は読みません、Desktop プロファイルは上記の独立した明示確認付き機能でのみ管理します。
- **Claude の API 換算コスト**: Claude Code のローカルセッションログと価格表 `anthropic-builtin-2026-10-14` で計算します。同じ応答はメッセージ ID で一度だけ数えます。キャッシュ書き込みは 5 分と 1 時間に分け、Fast 料金は別です。未知のモデルに正確な費用は出しません。日界はローカルタイムゾーンです。
- **Gemini のクォータ**: 自動取得は既定でオンです。Quosparr は、インストール済みの `agy` CLI が現在の Antigravity アカウントに返す JSON の使用量データから、得られた項目を表示します。クォータを取得できない場合は前回の値を保持します。直接取得は既定でオフで、CLI がなく明示的に有効にした場合のみ使えます。文書化されていない Cloud Code エンドポイント（`cloudcode-pa.googleapis.com` / `daily-cloudcode-pa.googleapis.com`）で `loadCodeAssist` と `retrieveUserQuotaSummary` を呼び出し、Google OAuth（`oauth2.googleapis.com`）でトークンを更新します。直接取得はアカウントのオンボーディングを行いません。
- **Gemini の API 換算コスト**: App（`~/.gemini/antigravity`）、`agy`（`~/.gemini/antigravity-cli`）、ACP クライアント（`~/.gemini/antigravity-acp` と、`~/.t3` または `$T3CODE_HOME` の T3 Code データ）のローカル会話データベースから token 使用量を読み、常に非公開の一時コピーを使います。同期済みの models.dev カタログだけで計算し（Gemini モデルは Google、Claude モデルは Anthropic の価格）、Anthropic のキャッシュ書き込みと未知のモデルに正確な費用は出しません。暗号化された会話は読み取り不可として数えます。
- **Grok のクォータ**: 公式 CLI の chat-proxy `/v1/billing?format=credits` エンドポイントのみを使います。ブラウザの Cookie は使わず、ローカルログからクォータを推測せず、API 課金も混ぜません。
- **Grok の API 換算コスト**: ローカルの `turn_completed` 使用量を `xai-builtin-2026-09-27` で計算し、入力、キャッシュ、出力、長いコンテキストの料金を区別します。`costUsdTicks` はサブスクリプションの会計値であり、API 換算コストには使いません。
- **Codex リセット更新**: 公開フィード [didcodexreset.com/api/status.json](https://didcodexreset.com/api/status.json) から取得します。非公式で参考情報にすぎず、遅れることがあります。
- チャートの「公式統計（全デバイス）」は現在のアカウントに属し、「ローカルログ（全セッション）」はこの端末をスキャンするため、複数のアカウントにまたがることがあります。両者は一方がもう一方の部分集合というわけではなく、引き算してはいけません。どちらの Codex の日次値も UTC の日で集計されます。

## 開発

メインアプリは Go と [mygo](https://github.com/egoist/mygo) のネイティブ UI で書かれており、Go と mygo のバージョンは `go.mod` で固定されています。macOS のウィジェット拡張は引き続き Swift です。

```bash
go test ./...
go vet ./...
go build ./...
```

実際のアカウントや設定に影響しないよう、一時的な HOME と別の設定ドメインを使って実行します。

```bash
QUOSPARR_TEST_HOME="$(mktemp -d)"
HOME="$QUOSPARR_TEST_HOME" QUOSPARR_PREFS_DOMAIN=com.quosparr.app.v1-test go run .
HOME="$QUOSPARR_TEST_HOME" QUOSPARR_PREFS_DOMAIN=com.quosparr.app.v1-test go run . --self-check
```

セルフチェックはネットワークリクエストを行わず、資格情報も読み込みません。現時点では、バージョン、プラットフォーム、独自ディレクトリの権限、ロック、Codex の auth とセッションインデックスの有無を確認します。それ以外の診断は `not ported yet` と表示されます。

macOS の開発用パッケージをビルドします（アップデーターは無効。`ARCH=arm64` または `ARCH=x86_64` を任意で指定可能）。

```bash
V1_DEVELOPMENT_PACKAGE=1 bash Scripts/package-v1-app.sh
```

Windows / Linux のパッケージ化とリリース確認については [docs/v1-release.md](docs/v1-release.md)、貢献に関する注意は [CONTRIBUTORS.md](CONTRIBUTORS.md) を参照してください。

## コミュニティ

- [LinuxDO](https://linux.do/)

## ライセンス

このプロジェクトはリポジトリの [LICENSE](LICENSE) に従います。
