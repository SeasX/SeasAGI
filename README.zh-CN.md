[🇬🇧 English](README.md) | [🇨🇳 中文](README.zh-CN.md) | [🇯🇵 日本語](README.ja.md) | [🇰🇷 한국어](README.ko.md)

---

# SeasAGI

**本地 LLM API 智能网关** — 开源客户端 + 服务端开源核心模式，统一管理多个 LLM Provider 渠道，提供智能路由、会话粘性、成本优化、全链路可观测性及团队协作治理。

> **安装 SeasAGI，把 Cursor / Claude Code 指向 `http://127.0.0.1:4318/v1`，你的 Key 永远不会离开本机。**
> 一个本地网关管理所有 Provider —— 遇到 429 自动回退，无需部署任何服务端。
> 一键接管多种Agent背后的LLM API，无需手动配置。
> 使用 Token 市场共享闲置订阅额度；多个免费通道集成利用。

## 下载 — v0.2.7

**[下载 SeasAGI v0.2.7（macOS / Windows）](https://github.com/SeasX/SeasAGI/releases)**

最新版本：v0.2.7（2026-12-06）— 11 种编码工具一键接入，客户端与服务端易用性全面加固。

Linux 桌面安装包尚未发布，可用 `SeasAGI-Client/scripts/build-linux.sh` 从源码构建客户端；服务端的 Linux 二进制每个版本都有。

桌面客户端**可以独立运行** —— 所有本地网关功能无需服务端即可使用。服务端是可选的，用于远程渠道、用量同步与团队治理。

## 快速开始 — 2 分钟

1. 下载并启动 SeasAGI 客户端。
2. 在**渠道管理**中添加你的 Provider API Key。
3. 把任意 API 客户端的 Base URL 改为 `http://127.0.0.1:4318/v1`
4. 在客户端使用网关的本地 Key（而不是 Provider Key）—— 完成。可以先用内置 **Playground** 试一下。

就这样。没有环境变量、不用生成密钥、客户端也无需部署服务端。

## 11 种编码工具一键接入

打开客户端的**客户端接入**页：可以直接为你写入配置（自动备份、漂移检测、可还原），也可以复制精确参数粘贴到工具里。

- **一键写入（7 种）**：Claude Code、Codex CLI、OpenCode、GitHub Copilot、Hermes Agent、OpenClaw、WorkBuddy
- **引导复制（4 种）**：Cursor、Trae、Cline、Qoder（配置由 GUI 或加密库管理，SeasAGI 不写盘）

Claude Code 填网关根地址 `http://127.0.0.1:4318`（SDK 自行追加 `/v1/messages`）；OpenAI 兼容工具填 `http://127.0.0.1:4318/v1`。完整矩阵与逐工具片段：[编码工具接入](SeasAGI-Client/README.zh-CN.md#一键接入编码工具11-种)。

网关启动失败时，客户端会明确告诉你原因（例如端口已被占用），而不是静默离线。

## 30 秒内你能获得什么

- **一键接管 Cursor / Claude Code** —— 设置 → MITM 内置代理，无需手动安装证书。
- **Key 只留在本机** —— API Key 仅存储于系统 Keychain，请求直连 Provider。
- **429 自动降级** —— 被限流的 Key 会被降权，流量自动回退，而不是让你的请求失败。
- **18 个 Provider、6 个协议转换器** —— OpenAI、Azure、Anthropic、Gemini、DeepSeek、Grok、Mistral、OpenRouter、Vertex、Ollama、智谱 GLM、Kimi、MiniMax、MiMo、豆包、混元、通义与 Relay，内置 OpenAI Chat / Responses、Anthropic、Gemini、Vertex 协议适配。
- **Token 市场** —— 在客户端内按周共享闲置订阅额度（我的订阅 / Provider 收益）。

---

## 概览

SeasAGI 是一个分层的 AI 网关平台，由三个子项目组成：

| 子项目 | 许可证 | 构建 | 说明 |
|--------|--------|------|------|
| `SeasAGI-Client/` | **GPL 3.0** 完全开源 | [![Build status](https://ci.appveyor.com/api/projects/status/github/SeasX/SeasAGI?svg=true)](https://ci.appveyor.com/project/SeasX/SeasAGI) | 原生桌面客户端（Wails + Go + React），本地统一网关，API Keys 永不上传 |
| `SeasAGI-Server/` | **AGPL 3.0** 开源自部署 | [![Build status](https://ci.appveyor.com/api/projects/status/github/SeasX/SeasAGI?svg=true)](https://ci.appveyor.com/project/SeasX/SeasAGI) | 社区版云端控制面：认证 / 渠道 / Provider 资源池 / 模型目录 / Combo CRUD / 用量 / 内嵌管理后台 / 基础中继转发 |
| `SeasAGI-Server-Enterprise/` | 闭源 | — | 企业版云端，包含多租户治理 / Combo 治理审批 / 管理后台。详见 [企业版 README](SeasAGI-Server-Enterprise/README.md) |

客户端可以**独立运行** — 所有本地网关功能无需服务端即可使用。云端是可选增值服务，提供远程加速渠道、用量同步、团队协作和企业治理。

---

## 核心能力

### 客户端（SeasAGI-Client）

| 能力 | 说明 |
|------|------|
| **统一 API 网关** | 本地 `localhost:4318`，OpenAI 兼容，无缝替换任意 API 客户端的 Base URL |
| **自适应智能路由** | Fallback / Round-Robin / Sticky 策略，Combo 步骤链编排（主 → 备 → 兜底） |
| **会话粘性** | 基于 SHA1 哈希的会话→步骤映射，30 分钟 TTL，防止对话中途切换模型 |
| **动态 429 惩罚降级** | PenaltyManager，429 +3（上限 10），成功 -1，2 分钟自然衰减 |
| **成本优化引擎** | 按模型/渠道分组分析 + 任务类型差异化建议 + 四种快速策略一键预设 |
| **18 个执行器 + 6 个转换器** | OpenAI / Azure / Anthropic / Gemini / DeepSeek / Grok / Mistral / OpenRouter / Vertex / Ollama / 智谱 GLM / Kimi / MiniMax / MiMo / 豆包 / 混元 / 通义 / Relay + 自动协议适配 |
| **全链路可观测性** | 错误分类分布 / 请求时间线 / 链路诊断 / Recharts 可视化 / 成本估算 |
| **自动健康检查与容错** | Key 健康检查（5 分钟探测 + 自动禁用）+ 逐 Key Cooldown + 熔断器 + 指数退避 |
| **本地优先 · 隐私安全** | API Keys 仅存储于 Keychain，恒定时间比较防止时序攻击，请求直连 Provider |
| **Combo 优化工作台** | 我的方案 / 优化建议 / 模板中心 / 执行分析 — 四个标签页，Combo 拖拽排序 |
| **Token 市场** | 闲置订阅额度按周订阅共享：模型级单价 + 周额度、容量位共享、平台先收并按周结算（5% 中继服务费）、原生协议透传（OpenAI Chat / Anthropic / Responses / Gemini）、上游用量计量、违约退款与争议处理；A 端节点模式让 OAuth 凭证不出本机 |
| **Playground 即时测试** | 内置聊天测试 UI，Combo 选择器 + 执行链可视化 + 步骤回退状态 |
| **i18n** | 中文 / 英文 / 日文 / 韩文 |

### 服务端社区版（SeasAGI-Server）

| 能力 | 说明 |
|------|------|
| 基础认证 | 登录 / 注册 / Token 刷新（bcrypt + JWT HS256） |
| 基础渠道管理 | 平台渠道 CRUD，API Keys 使用 AES-256-GCM 加密 |
| Provider 资源池 | 每渠道 API Key / 区域 / 环境资源，支持健康 + 权重 + 优先级选择 |
| 模型目录 | 模型元数据（上下文窗口 / 价格 / 模态）从 `model-catalog.yaml` 加载 |
| 基础 Combo | 用户级 Combo CRUD + 官方模板获取 |
| 基础用量统计 | 用户用量，按模型/渠道分组，时间线，错误分布 |
| 基础租户管理 | 成员、邀请链接、自定义渠道同步、配置快照 |
| 内嵌管理后台 | `/admin` SPA — 仪表盘 / 用户 / 用量 / 中继网关 / 渠道 / Combo / Token 市场 |
| SQLite 备份 | 在线备份（`VACUUM INTO`）/ SHA-256 校验 / 恢复 |
| 基础管理 API | 用户 / 方案 / 渠道 / Combo / 中继网关管理 |
| i18n | zh-CN / en / ja / ko |
| 中继基础转发 | 请求透传、健康检查、限流、链路追踪、模型目录 |

---

## 架构概览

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

## 开源 / 闭源边界

| 组件 | 许可证 | 开源范围 |
|------|--------|----------|
| `SeasAGI-Client/` | **GPL 3.0** | 完全开源，包括本地网关、Provider 执行器、路由策略、安全模块、前端 UI |
| `SeasAGI-Server/` | **AGPL 3.0** | 社区版开源，基础控制面 + 基础中继，可自部署 |
| `SeasAGI-Server-Enterprise/` | **闭源（BSL / EULA）** | 企业版，承载计费、多租户治理、Combo 治理、管理后台 |

---

## 仓库结构

```text
SeasAGI/
├── SeasAGI-Client/                开源客户端 (GPL 3.0)
│   ├── src-app/                    Wails 主源码 (Go + React)
│   ├── scripts/                    构建脚本
│   └── homebrew/                   Homebrew 分发公式
├── SeasAGI-Server/                开源服务端社区版 (AGPL 3.0)
│   ├── platform-api/               社区控制面
│   ├── relay-gateway/              社区中继数据面
│   ├── src-admin/                  管理后台前端（7 个页面）
│   ├── data/                       模型目录 (model-catalog.yaml)
│   ├── locales/                    i18n 语言文件 (zh-CN/en/ja/ko)
│   ├── deploy/                     部署脚本 + systemd + nginx
│   └── scripts/                    构建脚本
├── src-web/                       官网（静态 HTML）
│   ├── index.html                  落地页
│   └── assets/                     图标与图片
├── test-all.sh                    全量测试入口
├── test-client.sh                 客户端测试
├── test-server.sh                 服务端测试
├── SeasAGI.v5.md                  一页纸摘要
```

---

## 自部署服务端（可选，进阶）

如果你只需要桌面客户端，可跳过本节。只有需要远程渠道、用量同步或团队治理时才需要。

### 自部署服务端社区版

```bash
# 构建
bash SeasAGI-Server/scripts/build.sh

# 安装到 Linux 服务器（需要 root）
sudo bash SeasAGI-Server/deploy/install.sh

# 配置环境变量
vi /etc/seasagi/platform-api.env
# 同时编辑 relay-gateway.env：共享 JWT 密钥必须一致

# 启动服务
sudo systemctl enable --now seasagi-platform-api
sudo systemctl enable --now seasagi-relay-gateway
```

#### 必需环境变量

生产模式（`GIN_MODE=release`）下，必需密钥缺失或仍为 `change-me*` 占位值时服务端拒绝启动。社区版强制校验 `JWT_SECRET`、`JWT_REFRESH_SECRET`、`ADMIN_SECRET`、`SEASAGI_DATA_KEY`；企业版还强制 `INTERNAL_API_TOKEN`、`SEASAGI_SNAPSHOT_KEY`、`SEASAGI_MARKET_SIGNING_KEY`。每个密钥可用 `openssl rand -hex 32` 生成（`SEASAGI_DATA_KEY` 使用 32 字节随机串）。开发模式（`GIN_MODE=debug` 或显式 `SEASAGI_ALLOW_DEV_SECRETS=1`）才会自动补全临时密钥。

同时设置：

- `CORS_ALLOWED_ORIGINS`：逗号分隔、精确匹配；默认仅回环来源，生产环境禁止 `*`。
- `MAX_REQUEST_BODY_BYTES`（platform-api，默认 `8388608`，即 8MB）与 `RELAY_MAX_REQUEST_BODY_BYTES`（relay-gateway，默认 `67108864`，即 64MB）。
- `TRACE_RETENTION_DAYS`（默认 `30`，`<=0` 关闭清理）与 `TRACE_PURGE_INTERVAL_HOURS`（默认 `6`）；启动即清理一次，之后周期执行。

#### 启动后自检

```bash
# 1）健康检查
curl -fsS http://127.0.0.1:9318/healthz

# 2）管理接口拒绝匿名访问（预期 401）
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:9318/api/v1/admin/users

# 3）未列入白名单的 Origin 跨域预检被拒
#    （预期响应中没有 Access-Control-Allow-Origin 头）
curl -s -D - -o /dev/null -X OPTIONS \
  -H 'Origin: https://evil.example' \
  -H 'Access-Control-Request-Method: POST' \
  http://127.0.0.1:9318/api/v1/auth/login | grep -i '^access-control-allow-origin'
```

---

## 构建

### 一键构建（所有版本）

```bash
# 构建客户端 + 服务端社区版 + 服务端企业版
bash ./build-all.sh

# 多平台客户端
bash ./build-all.sh --platform darwin/amd64,darwin/arm64,linux/amd64
```

### 单独构建

```bash
# 客户端
bash SeasAGI-Client/scripts/build.sh

# 服务端社区版
bash SeasAGI-Server/scripts/build.sh

# 服务端企业版
bash SeasAGI-Server-Enterprise/scripts/build.sh
```

### 构建产物

| 产物 | 路径 |
|------|------|
| 客户端应用 | `SeasAGI-Client/src-app/build/bin/` |
| 客户端 DMG | `SeasAGI-Client/build/` |
| 服务端社区版二进制 | `SeasAGI-Server/build/` |
| 服务端企业版二进制 | `SeasAGI-Server-Enterprise/build/` |

---

## 技术栈

| 层级 | 技术 |
|------|------|
| 前端 | React + TypeScript + Vite + Zustand + @dnd-kit + Zod + Recharts |
| 桌面框架 | Wails v2 (Go + WebView) |
| 客户端后端 | Go（本地网关 / 路由引擎 / 成本优化 / Provider 执行器） |
| 服务端框架 | Go + Gin |
| 数据库 | SQLite |
| 部署 | systemd + nginx |
| 客户端分发 | Homebrew Cask / DMG / Binary |

---

## 文档

- [一页纸摘要](SeasAGI.v5.md)
- [系统架构设计文档](web-docs/系统架构设计文档.v5.md)
- [开源分析](开源分析.md)
- [客户端 README](SeasAGI-Client/README.md)
- [服务端社区版 README](SeasAGI-Server/README.md)
- [服务端企业版 README](SeasAGI-Server-Enterprise/README.md)

---

## 许可证

- `SeasAGI-Client/` — **GPL 3.0**，完全开源
- `SeasAGI-Server/` — **AGPL 3.0**，社区版开源自部署
- `SeasAGI-Server-Enterprise/` — **闭源（BSL / EULA）**，用于商业部署

---

## 社区

- [GitHub Issues](https://github.com/SeasX/SeasAGI/issues) — 报告 Bug / 提交建议
- [GitHub Releases](https://github.com/SeasX/SeasAGI/releases) — 下载最新版本

---
