[🇬🇧 English](README.md) | [🇨🇳 中文](README.zh-CN.md) | [🇯🇵 日本語](README.ja.md) | [🇰🇷 한국어](README.ko.md)

---

# SeasAGI Client

[![Build status](https://ci.appveyor.com/api/projects/status/github/SeasX/SeasAGI?svg=true)](https://ci.appveyor.com/project/SeasX/SeasAGI)
[![macOS](https://img.shields.io/badge/platform-macOS-blue)](https://github.com/SeasX/SeasAGI)
[![Linux](https://img.shields.io/badge/platform-Linux-blue)](https://github.com/SeasX/SeasAGI)
[![Windows](https://img.shields.io/badge/platform-Windows-blue)](https://github.com/SeasX/SeasAGI)
[![License](https://img.shields.io/badge/license-GPL%20v3-green)](LICENSE)

客户端子项目，保留桌面端主线源码与客户端构建脚本。

## 一键接入编码工具（11 种）

> **这是从编码工具使用 SeasAGI 最快的方式。** 启动客户端，打开左侧「客户端接入」：写入型点「一键写入」，引导型点「复制参数」。SeasAGI 会写入正确配置、备份原文件，并可随时「还原」。不需要代理，不需要改环境变量。

### 60 秒上手

1. 启动 SeasAGI，并至少启用一个渠道。
2. 保持本地网关运行（默认 `http://127.0.0.1:4318`）。浏览器打开该地址可查看端点速查与 `/health`。
3. 打开「客户端接入」；工具需要 Token 时，从「访问令牌」页复制。
4. 选择工具后点「一键写入」或「复制参数」：

| 工具 | 模式 | 配置文件 / 入口 | 关键点 |
|---|---|---|---|
| Claude Code | 写入 | `~/.claude/settings.json` | `ANTHROPIC_BASE_URL` 用网关**根地址**（不带 `/v1`） |
| Codex CLI | 写入 | `~/.codex/config.toml` | 受管块 + `model_provider = "seasagi"` + `wire_api = "chat"` |
| OpenCode | 写入 | `~/.config/opencode/opencode.json` | `@ai-sdk/openai-compatible`；`baseURL` 带 `/v1` |
| GitHub Copilot | 写入 | VS Code `User/chatLanguageModels.json` + CLI 环境变量 | Custom Endpoint / `COPILOT_PROVIDER_*` |
| Hermes Agent | 写入 | `~/.hermes/config.yaml` | 简单 `model:` 块，`provider: openai-api` |
| OpenClaw | 写入 | `~/.openclaw/openclaw.json` | `models.providers.seasagi` + 默认模型 ref |
| WorkBuddy | 写入 | `~/.workbuddy-ai/models.json` | 完整 `/v1/chat/completions` 地址 |
| Cursor | 引导 | Settings → Models → Override OpenAI Base URL | 把参数填入 GUI |
| Trae | 引导 | Settings → Models → Add Model → Custom | 选 OpenAI Chat Completions |
| Cline | 引导 | Cline 设置 → API Provider → OpenAI Compatible | 复制 Base URL + Key |
| Qoder | 引导 | Settings → Models → Add model → Custom | OpenAI Compatible → Chat Completions API |

引导型工具的模型配置由应用 GUI 或加密存储管理，SeasAGI 不写文件，但会把 Base URL、Key、模型名一次性复制给你。

### 写入规则

- **合并而非覆盖**：保留已有 JSON 字段与其它 provider；Codex 使用 `# >>> SeasAGI >>>` / `# <<< SeasAGI <<<` 受管块；Hermes 仅替换简单的顶层 `model:` 块，复杂 YAML 会拒绝。
- **自动备份**：写入前把原文件复制为 `<file>.seasagi.bak`。
- **安全还原**：若你在写入后又改过文件，「还原」会拒绝覆盖。
- **凭据**：含 Token 的文件按 `0600` 写入；Token 不会回传到界面。

### 手动配置

Claude Code（`~/.claude/settings.json`）：

```json
{
  "env": {
    "ANTHROPIC_BASE_URL": "http://127.0.0.1:4318",
    "ANTHROPIC_AUTH_TOKEN": "<gateway-token>"
  }
}
```

Codex CLI（`~/.codex/config.toml`），随后执行 `export SEASAGI_API_KEY=<gateway-token>`：

```toml
model = "gpt-4o-mini"
model_provider = "seasagi"

[model_providers.seasagi]
name = "SeasAGI"
base_url = "http://127.0.0.1:4318/v1"
env_key = "SEASAGI_API_KEY"
wire_api = "chat"
```

OpenCode（`~/.config/opencode/opencode.json`）：

```json
{
  "$schema": "https://opencode.ai/config.json",
  "provider": {
    "seasagi": {
      "npm": "@ai-sdk/openai-compatible",
      "name": "SeasAGI",
      "options": { "baseURL": "http://127.0.0.1:4318/v1", "apiKey": "<gateway-token>" },
      "models": { "gpt-4o-mini": { "name": "gpt-4o-mini" } }
    }
  }
}
```

### 其它写入型工具

GitHub Copilot CLI：

```bash
export COPILOT_PROVIDER_TYPE=openai
export COPILOT_PROVIDER_BASE_URL=http://127.0.0.1:4318/v1
export COPILOT_PROVIDER_API_KEY=<gateway-token>
export COPILOT_MODEL=gpt-4o-mini
export COPILOT_PROVIDER_WIRE_API=completions
```

Hermes Agent（`~/.hermes/config.yaml`）：

```yaml
model:
  provider: "openai-api"
  default: "gpt-4o-mini"
  base_url: "http://127.0.0.1:4318/v1"
  api_mode: "chat_completions"
  api_key: "<gateway-token>"
```

OpenClaw（`~/.openclaw/openclaw.json`）：

```json
{ "models": { "providers": { "seasagi": {
    "baseUrl": "http://127.0.0.1:4318/v1", "apiKey": "<gateway-token>",
    "api": "openai-completions",
    "models": [{ "id": "gpt-4o-mini", "name": "gpt-4o-mini" }] } } },
  "agents": { "defaults": { "model": { "primary": "seasagi/gpt-4o-mini" } } } }
```

WorkBuddy（`~/.workbuddy-ai/models.json`）：

```json
{ "models": [{ "id": "seasagi-gpt-4o-mini", "name": "SeasAGI · gpt-4o-mini",
  "vendor": "local", "provider": "openai",
  "url": "http://127.0.0.1:4318/v1/chat/completions",
  "apiKey": "<gateway-token>", "supportsToolCall": true,
  "maxInputTokens": 128000, "maxOutputTokens": 16000 }] }
```

## 目录

```text
SeasAGI-Client/
├── README.md
├── homebrew/
├── scripts/
│   ├── build.sh
│   ├── build-macos.sh
│   ├── build-linux.sh
│   ├── build-windows.sh
│   └── dev.sh
└── src-app/
    ├── app.go
    ├── main.go
    ├── wails.json
    ├── frontend/
    ├── internal/
    └── build/
```

## 职责

- `src-app`：Wails v2 桌面客户端主线源码
- `src-app/frontend`：React + Vite + TypeScript 前端（含 @dnd-kit 拖拽 + Zod 校验）
- `src-app/internal`：本地网关、路由、OAuth、本地访问令牌、日志、优化、用量等 Go 模块
- `scripts/build.sh`：客户端构建入口，按当前 OS 自动分发
- `scripts/build-macos.sh`：macOS 构建 + DMG 打包
- `scripts/build-linux.sh`：Linux（Ubuntu/CentOS）构建
- `scripts/build-windows.sh`：Windows 构建
- `scripts/dev.sh`：Wails 本地开发入口
- `homebrew/seasagi.rb`：macOS Homebrew 分发 formula

## v5 核心能力

### 组合优化工作台（统一入口）

左侧导航已融合为"组合优化"单入口，工作台内分 4 个标签页：

- **我的方案**：本地/官方/团队三层 Combo 视图 + 来源标签 + 云端同步（Fetch/Push/Update/Delete）
- **优化建议**：智能优化多步回退建议 + 结构差异预览 + 一键应用为 Combo
- **模板中心**：官方/团队模板搜索、刷新、套用
- **执行分析**：Combo 命中率/回退率/平均尝试次数分析面板

### 模型级 Combo

- Combo 本质是"故障回退编排"：主模型 → 备用模型 → 保底模型（primary/backup/last_resort 三步角色语义）
- 步骤链编辑 + 拖拽排序（@dnd-kit）+ 步骤级 channel_id + model 绑定
- Fallback / Round-Robin 策略 + Sticky Uses 配置
- 云端同步完整：`FetchCloudCombos` / `PushCloudCombo` / `UpdateCloudCombo` / `DeleteCloudCombo`
- 本地迁移器 `migrateModelCombos()` 自动补齐旧数据到统一 Schema（combo_id/logical_name/display_name/status/source/version）
- Playground 即时测试：Combo 选择器 + 执行链可视化 + 步骤回退状态显示（step_role badge）

### 智能优化与 Combo 协同

- 优化器支持多步回退建议（primary/backup/last_resort）
- `PreviewComboOptimization` 实现结构差异预览（当前步骤 vs 建议步骤）
- `ApplyComboOptimization` 支持新建/覆盖更新 Combo
- `ApplyRecommendation` 支持一键生成 Combo
- 推荐显式区分：模型替换建议 / 回退链增强建议 / 运行参数建议

### 路由与策略

- Fallback / Round-Robin / Sticky 三种基础策略
- Combo 步骤链（显式 channel + model 组合）
- 会话粘滞路由：基于首条 user message SHA1 哈希的 session→step 映射，30min TTL
- 动态 429 惩罚降级：PenaltyManager，429 +3（上限 10），成功 -1，2min 自然衰减
- Fallback 排序预设：intelligence / speed / budget 一键重排
- Combo 步骤拖拽排序（@dnd-kit）

### 步骤内 Provider/Channel 候选池（OpenRouter 借鉴成果）

- 每个 Step 不再只支持单一固定 channel，支持多候选承载池
- 步骤内排序规则：按稳定性/成本/延迟/吞吐自动重排候选
- 请求级动态约束：`max_price`、`max_latency_ms`、`data_policy`、`allow_cross_provider_fallback`
- 工具调用（tool-calling）请求独立路由策略（优先 tool success rate 高的 provider）
- 快捷策略别名：稳定优先 / 成本优先 / 速度优先 / 工具优先
- 任务类型感知（task_profile）：chat / tools / json / long_context / batch_low_cost 差异化执行

### Provider 与容错

- 18 种 Provider 执行器：OpenAI / Azure / Anthropic / Gemini / DeepSeek / Grok / Mistral / OpenRouter / Vertex / Ollama / 智谱 GLM / Kimi / MiniMax / MiMo / 豆包 / 混元 / 通义 / Relay
- 6 种格式翻译：OpenAI Chat / OpenAI Responses / Anthropic / Gemini / Vertex AI / Passthrough
- 多 Key 轮转 + 指数退避 + 熔断器 + 7 条错误规则
- Key 健康检查：HealthChecker，5min 定时探活，连续 3 次失败自动标记 unhealthy
- Key 级 Cooldown：CooldownManager，per-key 120s TTL，429 时设置冷却
- Provider 级健康评分参与运行时排序决策
- 企业 BYOK / 平台共享容量双层回退策略
- 多模态内容扁平化：text-only array content 自动合并为 string

### Combo 运行时埋点与指标

- `ComboRouteMetrics`：请求次数 / 回退次数 / Step1 命中率 / 末步命中率
- `step_role` 已传播到 RouteStep 日志（primary/backup/last_resort）
- `GetComboRouteMetrics` 已暴露到前端
- `ExecAnalysisPage` 展示命中率概览条形图 + 平均尝试次数 + Combo 详情面板

### 安全

- Keychain 集成安全存储
- 常量时间 Key 比较（crypto/subtle.ConstantTimeCompare）
- Zod 前端表单校验
- 隧道远程访问（Cloudflare Tunnel + Tailscale Funnel）
- OAuth 2.0 PKCE（4 Provider + Token 自动刷新）
- 云同步完整性：远端配置文件均为 HMAC-SHA256 签名信封。需配置 `SEASAGI_SYNC_HMAC_KEY`（多设备保持一致），或由客户端生成并保存到系统安全存储；密钥缺失或验签失败时拒绝应用远端文件（fail-closed），旧的未签名远端文件将无法拉取。
- 信任边界：请求信封仅提供传输机密性（TLS 已覆盖同等目标），不是鉴权边界；设备绑定只是展示/审计线索，`device_id` 由客户端生成，不能用于席位或试用限制；授权、计价、额度、模型范围与结算周期一律由服务端裁决，客户端字段视为不可信输入。

### MITM 代理 — 一键接管 AI API 流量

- **一键开关**：设置页 → MITM 标签页，一键启停，无需手动配置证书
- **自动 CA 信任**：自动生成根 CA 并安装到 macOS/Linux/Windows 系统信任链，按域名动态签发证书（23h TTL 缓存）
- **系统代理集成**：自动设置操作系统级 HTTP/HTTPS 代理，透明拦截所有匹配流量
- **域名白名单**：可配置需要接管的 API 域名（默认：OpenAI、Anthropic、Gemini、DeepSeek、Grok、OpenRouter），运行时动态增删
- **连通性检查**：内置域名级「测试」按钮，一键验证接管状态、可达性和延迟
- **本地网关路由**：被接管的 HTTPS 流量透明转发到本地 SeasAGI 网关，统一路由、优化和可观测
- **实时拦截日志**：最近 20 条拦截请求的实时表格（方法、域名、路径、状态码、延迟），每 3 秒自动刷新
- **CLI 兼容提示**：自动检测用户 Shell（bash/zsh/fish/PowerShell/cmd），提供可复制的 `export` / `unset` 命令，终端工具也能轻松接管
- **崩溃恢复**：重启时自动清理残留系统代理，健康探针 goroutine 检测代理异常后自动停止
- **透传安全**：未匹配域名透明隧道转发，60 秒超时保护，不影响正常上网

#### 已知局限（不接管）

一键接管基于系统代理（HTTP/HTTPS over TCP）与本地 CA 实现，以下流量属于客观盲区，无法被监控或治理：

- **HTTP/3（QUIC / UDP 443）**：系统代理仅接管 TCP，基于 UDP 的流量不会被拦截
- **h2 / gRPC 长连接**：仅对标准 HTTP/HTTPS 请求做解析与治理，gRPC 等二进制长连接不被改写
- **证书固定（Certificate Pinning）客户端**：内置证书校验的应用会拒绝本地 CA，从而绕过 MITM
- **不读取系统代理的进程**：自行实现网络栈或显式指定代理的 CLI/工具，需手动设置环境变量（见「CLI 兼容提示」）
- **未纳入接管域名清单的流量**：仅清单内的域名会被转发到本地网关

> WebSocket（ws/wss）流量已复用同一网关主链路，可正常接管与记账。

### 体验

- Playground 即时测试页面
- RTK Token 压缩（9 种输出类型自动检测）
- Caveman 精简输出（4 种风格）
- Reasoning Content 注入
- MCP 工具去重
- i18n（中文/英文/日语/韩语）

## 版本号管理

版本号统一由单一文件维护，构建时注入前端，运行时无需依赖该文件。

### 版本号源

[`scripts/version.txt`](scripts/version.txt) 是唯一的版本号定义文件：

```
0.2.7
```

- 更新版本号只需修改此文件
- 可通过环境变量 `SEASAGI_VERSION` 临时覆盖（如 `SEASAGI_VERSION=1.0.0 bash build-all.sh`）

### 构建时注入流程

1. 各平台构建脚本（`build-macos.sh` / `build-linux.sh` / `build-windows.sh`）启动时读取 `scripts/version.txt`
2. 将版本号通过 `export VITE_APP_VERSION="$VERSION"` 注入前端构建环境
3. Vite 构建时，`import.meta.env.VITE_APP_VERSION` 被编译为静态值写入前端产物
4. Wails 将前端产物打包进桌面客户端二进制中
5. 同一版本号通过 `-ldflags "-X .../internal/buildinfo.Version=$VERSION"` 注入 Go 侧，「关于」菜单、`/api/info` 与更新检查显示同一版本

### 前端展示

客户端界面左上角 Logo 右侧显示版本号徽标：

```
[icon] SeasAGI  v0.2.7
```

实现位置：[`Layout.tsx`](src-app/frontend/src/components/Layout.tsx) 中使用 `import.meta.env.VITE_APP_VERSION` 渲染。

### 构建后的独立性

版本号在构建时已编译为静态值嵌入前端产物，`scripts/version.txt` 不会被打包进客户端。客户端运行完全独立于该文件。

## 常用命令

```bash
# 启动客户端开发模式
bash SeasAGI-Client/scripts/dev.sh

# 编译当前平台客户端
bash SeasAGI-Client/scripts/build.sh

# 编译指定平台
bash SeasAGI-Client/scripts/build-macos.sh   # macOS
bash SeasAGI-Client/scripts/build-linux.sh    # Linux (Ubuntu/CentOS)
bash SeasAGI-Client/scripts/build-windows.sh  # Windows
```

## 构建产物

- `SeasAGI-Client/src-app/build/bin/SeasAGI.app`
- `SeasAGI-Client/src-app/build/bin/SeasAGI.exe`
- `SeasAGI-Client/src-app/build/bin/SeasAGI`
- `SeasAGI-Client/build/SeasAGI-<version>.dmg`（仅 macOS）

## Linux 依赖

Ubuntu/Debian:
```bash
sudo apt install libgtk-3-dev libwebkit2gtk-4.0-dev build-essential
```

CentOS/RHEL:
```bash
sudo yum install gtk3-devel webkit2gtk3-devel
```