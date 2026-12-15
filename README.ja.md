[🇬🇧 English](README.md) | [🇨🇳 中文](README.zh-CN.md) | [🇯🇵 日本語](README.ja.md) | [🇰🇷 한국어](README.ko.md)

---

# SeasAGI

**ローカル LLM API インテリジェントゲートウェイ** — オープンソースクライアント + サーバーオープンコアモデル、複数の LLM Provider チャネルを統合管理し、インテリジェントルーティング、セッションスティッキネス、コスト最適化、フルチェーンの可観測性、チーム協調ガバナンスを提供します。

> **SeasAGI をインストールし、Cursor / Claude Code を `http://127.0.0.1:4318/v1` に向けるだけで、あなたのキーはマシンの外に出ません。**
> すべての Provider を 1 つのローカルゲートウェイで。429 に当たっても自動フォールバックし、サーバーのセットアップは不要です。
> さまざまな Agent の背後にある LLM API をワンクリックで引き継ぎ、手動設定は不要。
> Token マーケットで未使用のサブスクリプション枠を共有し、複数の無料チャネルをまとめて活用。

## ダウンロード — v0.2.7

**[SeasAGI v0.2.7 をダウンロード（macOS / Windows）](https://github.com/SeasX/SeasAGI/releases)**

最新リリース：v0.2.7（2026-12-06）— 11 種のコーディングツールをワンクリック接続、クライアント／サーバーの使い勝手を強化。

Linux 向けデスクトップインストーラは未公開です。クライアントは `SeasAGI-Client/scripts/build-linux.sh` でソースからビルドできます。サーバーの Linux バイナリは各リリースに含まれています。

デスクトップクライアントは**単体で動作**します — すべてのローカルゲートウェイ機能はサーバーなしで利用できます。サーバーは任意で、リモートチャネル、使用量同期、チームガバナンスに使用します。

## クイックスタート — 2 分

1. SeasAGI クライアントをダウンロードして起動します。
2. **チャネル管理**で Provider API Key を追加します。
3. 任意の API クライアントの Base URL を `http://127.0.0.1:4318/v1` に変更します。
4. クライアントでは Provider キーではなくゲートウェイのローカルキーを使用します — これで完了です。まずは内蔵の **Playground** で試してみてください。

これだけです。環境変数も、シークレットの生成も、クライアント用のサーバーデプロイも不要です。

## 11 種のコーディングツールをワンクリック接続

クライアントの**コーディングツール**ページを開くと、設定を自動で書き込む（バックアップ・ドリフト検出・元に戻す付き）か、貼り付けるだけの正確なパラメータを表示します。

- **自動書き込み（7 種）**：Claude Code、Codex CLI、OpenCode、GitHub Copilot、Hermes Agent、OpenClaw、WorkBuddy
- **ガイド付きコピー（4 種）**：Cursor、Trae、Cline、Qoder（設定は GUI または暗号化ストア管理のため、SeasAGI は書き込みません）

Claude Code はゲートウェイのルート `http://127.0.0.1:4318`（SDK が `/v1/messages` を追加）、OpenAI 互換ツールは `http://127.0.0.1:4318/v1` を使用します。全マトリクスとツール別スニペット：[コーディングツール接続](SeasAGI-Client/README.ja.md#コーディングツールをワンクリック接続11-種)。

ゲートウェイの起動に失敗した場合、クライアントは理由（例：ポート使用中）を明示します。

## 30 秒で得られるもの

- **Cursor / Claude Code をワンクリックで引き継ぎ** — 設定 → MITM の内蔵プロキシで、証明書の手動設定は不要。
- **キーはローカルに保持** — API キーは OS Keychain にのみ保存され、リクエストは Provider に直接送信されます。
- **429 の自動ダウングレード** — レート制限されたキーはペナルティを受け、リクエストを失敗させる代わりにトラフィックが自動でフォールバックします。
- **18 Provider・6 プロトコルトランスレータ** — OpenAI、Azure、Anthropic、Gemini、DeepSeek、Grok、Mistral、OpenRouter、Vertex、Ollama、智谱 GLM、Kimi、MiniMax、MiMo、豆包、混元、通义、Relay。OpenAI Chat / Responses、Anthropic、Gemini、Vertex のプロトコル適応を内蔵。
- **Token マーケット** — 未使用のサブスクリプション枠をクライアント内で週単位に共有（マイサブスクリプション / Provider 収益）。

---

## 概要

SeasAGI は 3 つのサブプロジェクトから構成される階層型 AI ゲートウェイプラットフォームです：

| サブプロジェクト | ライセンス | ビルド | 説明 |
|-------------|---------|-------|-------------|
| `SeasAGI-Client/` | **GPL 3.0** 完全オープンソース | [![Build status](https://ci.appveyor.com/api/projects/status/github/SeasX/SeasAGI?svg=true)](https://ci.appveyor.com/project/SeasX/SeasAGI) | ネイティブデスクトップクライアント（Wails + Go + React）、ローカル統合ゲートウェイ、API Keys はアップロードされない |
| `SeasAGI-Server/` | **AGPL 3.0** オープンソース セルフホスト可能 | [![Build status](https://ci.appveyor.com/api/projects/status/github/SeasX/SeasAGI?svg=true)](https://ci.appveyor.com/project/SeasX/SeasAGI) | コミュニティエディションクラウドコントロールプレーン：認証 / チャネル / Provider リソースプール / モデルカタログ / Combo CRUD / 使用量 / 組み込み管理ダッシュボード / 基本リレーフォワーディング |
| `SeasAGI-Server-Enterprise/` | クローズドソース | — | エンタープライズエディションクラウド、マルチテナントガバナンス / Combo ガバナンス承認 / 管理ダッシュボードを含む。[エンタープライズ README](SeasAGI-Server-Enterprise/README.md) を参照 |

クライアントは**単体で動作**可能 — すべてのローカルゲートウェイ機能は Server なしで動作します。クラウドはリモート高速チャネル、使用量同期、チーム協調、エンタープライズガバナンスを提供するオプションの付加価値サービスです。

---

## コア機能

### クライアント（SeasAGI-Client）

| 機能 | 説明 |
|------------|-------------|
| **統合 API ゲートウェイ** | ローカル `localhost:4318`、OpenAI 互換、任意の API クライアントの Base URL をシームレスに置き換え |
| **適応型インテリジェントルーティング** | フォールバック / ラウンドロビン / スティッキー戦略、Combo ステップチェーンオーケストレーション（プライマリ → バックアップ → 最終手段） |
| **セッションスティッキネス** | SHA1 ハッシュベースのセッション→ステップマッピング、30分 TTL、会話中のモデル切り替えを防止 |
| **動的 429 ペナルティ劣化** | PenaltyManager、429 +3（上限 10）、成功 -1、2分自然減衰 |
| **コスト最適化エンジン** | モデル/チャネル別グループ分析 + タスクタイプ別差分化提案 + 4つのクイック戦略ワンクリックプリセット |
| **18 Executor + 6 Translator** | OpenAI / Azure / Anthropic / Gemini / DeepSeek / Grok / Mistral / OpenRouter / Vertex / Ollama / 智谱 GLM / Kimi / MiniMax / MiMo / 豆包 / 混元 / 通义 / Relay + 自動プロトコル適応 |
| **フルチェーン可観測性** | エラー分類分布 / リクエストタイムライン / リンク診断 / Recharts 可視化 / コスト推定 |
| **自動ヘルスチェック & フォールトトレランス** | Key ヘルスチェック（5分プローブ + 自動無効化） + Key 単位 Cooldown + サーキットブレーカー + 指数バックオフ |
| **ローカルファースト · プライバシーセキュア** | API Keys は Keychain のみに保存、定数時間比較でタイミング攻撃を防止、リクエストは Provider に直接送信 |
| **Combo 最適化ワークベンチ** | マイプラン / 最適化提案 / テンプレートセンター / 実行分析 — 4タブ、Combo ドラッグ＆ドロップ並べ替え |
| **Token マーケット** | 未使用のサブスクリプション枠を週単位で共有：モデル別単価 + 週次クォータ、容量スロット共有、プラットフォーム収受 + 週次精算（5% 中継サービス料）、ネイティブプロトコル透過（OpenAI Chat / Anthropic / Responses / Gemini）、上流 usage 計測、違約返金と異議処理。A 側ノードモードで OAuth 認証情報はローカルに保持 |
| **Playground 即時テスト** | 内蔵チャットテスト UI、Combo セレクタ + 実行チェーン可視化 + ステップフォールバックステータス |
| **i18n** | 中国語 / 英語 / 日本語 / 韓国語 |

### サーバーコミュニティエディション（SeasAGI-Server）

| 機能 | 説明 |
|------------|-------------|
| 基本認証 | ログイン / 登録 / トークンリフレッシュ（bcrypt + JWT HS256） |
| 基本チャネル管理 | プラットフォームチャネル CRUD、API Keys は AES-256-GCM で暗号化 |
| Provider リソースプール | チャネルごとの API Key / リージョン / 環境リソース、ヘルス + ウェイト + 優先度選択 |
| モデルカタログ | モデルメタデータ（コンテキストウィンドウ / 価格 / モダリティ）を `model-catalog.yaml` からロード |
| 基本 Combo | ユーザーレベル Combo CRUD + 公式テンプレート取得 |
| 基本使用量統計 | ユーザー使用量、モデル/チャネル別グループ、タイムライン、エラー分布 |
| 基本テナント管理 | メンバー、招待リンク、カスタムチャネル同期、設定スナップショット |
| 組み込み管理ダッシュボード | `/admin` SPA — ダッシュボード / ユーザー / 使用量 / Relay ゲートウェイ / チャネル / Combo / Token マーケット |
| SQLite バックアップ | オンラインバックアップ（`VACUUM INTO`）/ SHA-256 検証 / 復元 |
| 基本管理 API | ユーザー / プラン / チャネル / Combo / Relay ゲートウェイ管理 |
| i18n | zh-CN / en / ja / ko |
| Relay 基本フォワーディング | リクエストパススルー、ヘルスチェック、レート制限、トレース、モデルカタログ |

---

## アーキテクチャ概要

```text
┌─────────────────────────────────────────────────────────────┐
│                    SeasAGI-Client (GPL 3.0)                  │
│                                                             │
│  ┌──────────┐  ┌──────────┐  ┌──────────┐  ┌─────────────┐ │
│  │  Local   │  │  Router  │  │   Cost   │  │  Full-chain │ │
│  │ Gateway  │  │  Engine  │  │Optimizer │  │  Observable │ │
│  │ :4318/v1 │  │Combo/    │  │Suggestions│  │Log/Diag/    │ │
│  │ OpenAI   │  │Fallback  │  │Quick Strat│  │Chart/Cost   │ │
│  └──────────┘  └──────────┘  └──────────┘  └─────────────┘ │
│  ┌───────────┐ ┌──────────┐  ┌──────────┐  ┌─────────────┐ │
│  │18 Executor│ │6 Translator│ │ Keychain │  │ Playground  │ │
│  │ Provider  │ │Protocol  │  │Secure    │  │Instant Test │ │
│  │           │ │Adaptation│  │Storage   │  │             │ │
│  └───────────┘ └──────────┘  └──────────┘  └─────────────┘ │
└──────────────────────┬──────────────────────────────────────┘
                       │ API Protocol
┌──────────────────────┴──────────────────────────────────────┐
│                SeasAGI-Server  /  -Enterprise               │
│                                                             │
│  ┌───────────────────────┐  ┌─────────────────────────────┐ │
│  │  Community (AGPL 3.0) │  │  Enterprise (Closed-source) │ │
│  │                       │  │                             │ │
│  │  Basic Auth · Channel │  │  Billing · Plan Gatekeeping │ │
│  │  Combo CRUD · Usage   │  │  Multi-tenant · Combo Gov.  │ │
│  │  Relay Fwd · Deploy   │  │  Token Market · BYOK        │ │
│  │                       │  │  Advanced Metrics · BYOK    │ │
│  │                       │  │  Admin Dashboard · SSO/SCIM │ │
│  └───────────────────────┘  └─────────────────────────────┘ │
│  ┌─────────────────────────────────────────────────────────┐ │
│  │  relay-gateway: Relay data plane, multi-modal fwd +    │ │
│  │                 health check + trace                    │ │
│  └─────────────────────────────────────────────────────────┘ │
└─────────────────────────────────────────────────────────────┘
```

---

## オープンソース / クローズドソース境界

| コンポーネント | ライセンス | オープンソース範囲 |
|-----------|---------|-------------------|
| `SeasAGI-Client/` | **GPL 3.0** | 完全オープンソース、ローカルゲートウェイ、Provider Executor、ルーティング戦略、セキュリティモジュール、フロントエンド UI を含む |
| `SeasAGI-Server/` | **AGPL 3.0** | コミュニティエディションオープンソース、基本コントロールプレーン + 基本リレー、セルフホスト可能 |
| `SeasAGI-Server-Enterprise/` | **クローズドソース（BSL / EULA）** | エンタープライズエディション、課金、マルチテナントガバナンス、Combo ガバナンス、管理ダッシュボードを搭載 |

---

## リポジトリ構造

```text
SeasAGI/
├── SeasAGI-Client/                オープンソースクライアント (GPL 3.0)
│   ├── src-app/                    Wails メインソース (Go + React)
│   ├── scripts/                    ビルドスクリプト
│   └── homebrew/                   Homebrew 配布フォーミュラ
├── SeasAGI-Server/                オープンソースサーバーコミュニティエディション (AGPL 3.0)
│   ├── platform-api/               コミュニティコントロールプレーン
│   ├── relay-gateway/              コミュニティリレーデータプレーン
│   ├── src-admin/                  管理ダッシュボードフロントエンド（7 ページ）
│   ├── data/                       モデルカタログ (model-catalog.yaml)
│   ├── locales/                    i18n 言語ファイル (zh-CN/en/ja/ko)
│   ├── deploy/                     デプロイスクリプト + systemd + nginx
│   └── scripts/                    ビルドスクリプト
├── src-web/                       公式サイト（静的 HTML）
│   ├── index.html                  ランディングページ
│   └── assets/                     アイコン & 画像
├── test-all.sh                    全テストスイートエントリ
├── test-client.sh                 クライアントテスト
├── test-server.sh                 サーバーテスト
├── SeasAGI.v5.md                  一ページサマリー
```

---

## サーバーのセルフホスト（任意・上級者向け）

デスクトップクライアントのみを使う場合はこのセクションをスキップしてください。リモートチャネル、使用量同期、チームガバナンスが必要な場合にのみ必要です。

### サーバーコミュニティエディションのセルフホスト

```bash
# ビルド
bash SeasAGI-Server/scripts/build.sh

# Linux サーバーにインストール（root 権限必要）
sudo bash SeasAGI-Server/deploy/install.sh

# 環境変数を設定
vi /etc/seasagi/platform-api.env
# 併せて relay-gateway.env も編集：共有 JWT シークレットを一致させる

# サービスを起動
sudo systemctl enable --now seasagi-platform-api
sudo systemctl enable --now seasagi-relay-gateway
```

#### 必須環境変数

本番モード（`GIN_MODE=release`）では、必須シークレットが未設定または `change-me*` のプレースホルダーのままだと起動を拒否します。コミュニティ版は `JWT_SECRET`、`JWT_REFRESH_SECRET`、`ADMIN_SECRET`、`SEASAGI_DATA_KEY` を強制し、エンタープライズ版はさらに `INTERNAL_API_TOKEN`、`SEASAGI_SNAPSHOT_KEY`、`SEASAGI_MARKET_SIGNING_KEY` を強制します。各シークレットは `openssl rand -hex 32` で生成できます（`SEASAGI_DATA_KEY` は 32 バイトのランダム文字列）。開発モード（`GIN_MODE=debug` または明示的な `SEASAGI_ALLOW_DEV_SECRETS=1`）の場合のみ、一時シークレットを自動補完します。

併せて設定：

- `CORS_ALLOWED_ORIGINS`：カンマ区切り・完全一致。デフォルトはループバックのみで、本番環境では `*` を拒否。
- `MAX_REQUEST_BODY_BYTES`（platform-api、デフォルト `8388608` = 8MB）と `RELAY_MAX_REQUEST_BODY_BYTES`（relay-gateway、デフォルト `67108864` = 64MB）。
- `TRACE_RETENTION_DAYS`（デフォルト `30`、`<=0` でパージ無効）と `TRACE_PURGE_INTERVAL_HOURS`（デフォルト `6`）。起動時に一度パージし、その後は定期実行。

#### 起動後のセルフチェック

```bash
# 1) ヘルスチェック
curl -fsS http://127.0.0.1:9318/healthz

# 2) 管理 API が匿名アクセスを拒否（401 を期待）
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:9318/api/v1/admin/users

# 3) ホワイトリスト外の Origin からのクロスオリジンプリフライトを拒否
#    （レスポンスに Access-Control-Allow-Origin ヘッダーがないことを期待）
curl -s -D - -o /dev/null -X OPTIONS \
  -H 'Origin: https://evil.example' \
  -H 'Access-Control-Request-Method: POST' \
  http://127.0.0.1:9318/api/v1/auth/login | grep -i '^access-control-allow-origin'
```

---

## ビルド

### ワンクリックビルド（全エディション）

```bash
# クライアント + サーバーコミュニティ + サーバーエンタープライズをビルド
bash ./build-all.sh

# マルチプラットフォームクライアント
bash ./build-all.sh --platform darwin/amd64,darwin/arm64,linux/amd64
```

### 個別ビルド

```bash
# クライアント
bash SeasAGI-Client/scripts/build.sh

# サーバーコミュニティエディション
bash SeasAGI-Server/scripts/build.sh

# サーバーエンタープライズエディション
bash SeasAGI-Server-Enterprise/scripts/build.sh
```

### ビルド成果物

| 成果物 | パス |
|----------|------|
| クライアントアプリ | `SeasAGI-Client/src-app/build/bin/` |
| クライアント DMG | `SeasAGI-Client/build/` |
| サーバーコミュニティバイナリ | `SeasAGI-Server/build/` |
| サーバーエンタープライズバイナリ | `SeasAGI-Server-Enterprise/build/` |

---

## 技術スタック

| レイヤー | 技術 |
|-------|------------|
| フロントエンド | React + TypeScript + Vite + Zustand + @dnd-kit + Zod + Recharts |
| デスクトップフレームワーク | Wails v2 (Go + WebView) |
| クライアントバックエンド | Go（ローカルゲートウェイ / ルーティングエンジン / コスト最適化 / Provider Executor） |
| サーバーフレームワーク | Go + Gin |
| データベース | SQLite |
| デプロイ | systemd + nginx |
| クライアント配布 | Homebrew Cask / DMG / Binary |

---

## ドキュメント

- [一ページサマリー](SeasAGI.v5.md)
- [システムアーキテクチャ設計ドキュメント](web-docs/系统架构设计文档.v5.md)
- [オープンソース分析](开源分析.md)
- [クライアント README](SeasAGI-Client/README.md)
- [サーバーコミュニティ README](SeasAGI-Server/README.md)
- [サーバーエンタープライズ README](SeasAGI-Server-Enterprise/README.md)

---

## ライセンス

- `SeasAGI-Client/` — **GPL 3.0**、完全オープンソース
- `SeasAGI-Server/` — **AGPL 3.0**、コミュニティエディションオープンソース セルフホスト可能
- `SeasAGI-Server-Enterprise/` — **クローズドソース（BSL / EULA）**、商用デプロイ向け

---

## コミュニティ

- [GitHub Issues](https://github.com/SeasX/SeasAGI/issues) — バグ報告 / 提案送信
- [GitHub Releases](https://github.com/SeasX/SeasAGI/releases) — 最新バージョンをダウンロード

---
