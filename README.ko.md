[🇬🇧 English](README.md) | [🇨🇳 中文](README.zh-CN.md) | [🇯🇵 日本語](README.ja.md) | [🇰🇷 한국어](README.ko.md)

---

# SeasAGI

**로컬 LLM API 지능형 게이트웨이** — 오픈소스 클라이언트 + 서버 오픈코어 모델, 다중 LLM Provider 채널 통합 관리, 지능형 라우팅, 세션 고착성, 비용 최적화, 전체 체인 관측 가능성 및 팀 협업 거버넌스 제공.

> **SeasAGI를 설치하고 Cursor / Claude Code를 `http://127.0.0.1:4318/v1`로 지정하면 키는 절대 로컬을 떠나지 않습니다.**
> 모든 Provider를 하나의 로컬 게이트웨이로 — 429를 만나면 자동으로 폴백되며, 서버 구축은 필요 없습니다.
> 다양한 Agent 뒤에 있는 LLM API를 원클릭으로 전환하고, 수동 설정은 필요 없습니다.
> 토큰 마켓으로 미사용 구독 할당량을 공유하고, 여러 무료 채널을 함께 활용하세요.

## 다운로드 — v0.2.7

**[SeasAGI v0.2.7 다운로드 (macOS / Windows)](https://github.com/SeasX/SeasAGI/releases)**

최신 릴리스: v0.2.7 (2026-12-06) — 11종 코딩 도구 원클릭 연결, 클라이언트·서버 사용성 전면 강화.

Linux 데스크톱 설치 파일은 아직 공개되지 않았습니다. 클라이언트는 `SeasAGI-Client/scripts/build-linux.sh`로 소스에서 빌드할 수 있고, 서버 Linux 바이너리는 모든 릴리스에 포함되어 있습니다.

데스크톱 클라이언트는 **독립적으로 실행**됩니다 — 모든 로컬 게이트웨이 기능은 서버 없이 작동합니다. 서버는 선택 사항이며 원격 채널, 사용량 동기화, 팀 거버넌스에 사용합니다.

## 빠른 시작 — 2분

1. SeasAGI 클라이언트를 다운로드하고 실행합니다.
2. **채널 관리**에서 Provider API Key를 추가합니다.
3. 임의의 API 클라이언트 Base URL을 `http://127.0.0.1:4318/v1`로 변경합니다.
4. 클라이언트에서는 Provider 키가 아닌 게이트웨이의 로컬 키를 사용합니다 — 끝입니다. 먼저 내장 **Playground**에서 시험해 보세요.

이게 전부입니다. 환경 변수도, 시크릿 생성도, 클라이언트용 서버 배포도 필요 없습니다.

## 11종 코딩 도구 원클릭 연결

클라이언트의 **코딩 도구** 페이지를 열면 설정을 자동으로 기록하거나(백업·변경 감지·복원 포함) 붙여넣기만 하면 되는 정확한 파라미터를 보여줍니다.

- **자동 기록 (7종)**: Claude Code, Codex CLI, OpenCode, GitHub Copilot, Hermes Agent, OpenClaw, WorkBuddy
- **안내 후 복사 (4종)**: Cursor, Trae, Cline, Qoder (설정이 GUI 또는 암호화 저장소에 있어 SeasAGI는 기록하지 않습니다)

Claude Code는 게이트웨이 루트 `http://127.0.0.1:4318`(SDK가 `/v1/messages` 추가), OpenAI 호환 도구는 `http://127.0.0.1:4318/v1`을 사용합니다. 전체 매트릭스와 도구별 스니펫: [코딩 도구 연결](SeasAGI-Client/README.ko.md#코딩-도구-원클릭-연결-11종).

게이트웨이 시작에 실패하면 클라이언트가 이유(예: 포트 사용 중)를 명확히 알려줍니다.

## 30초 만에 얻는 것

- **Cursor / Claude Code 원클릭 전환** — 설정 → MITM 내장 프록시, 수동 인증서 설치 불필요.
- **키는 로컬에 유지** — API 키는 OS Keychain에만 저장되고 요청은 Provider로 직접 전송됩니다.
- **429 자동 다운그레이드** — 속도 제한된 키는 페널티를 받고 요청 실패 대신 트래픽이 자동으로 폴백됩니다.
- **18개 Provider · 6개 프로토콜 변환기** — OpenAI, Azure, Anthropic, Gemini, DeepSeek, Grok, Mistral, OpenRouter, Vertex, Ollama, 智谱 GLM, Kimi, MiniMax, MiMo, 豆包, 混元, 通义, Relay. OpenAI Chat / Responses, Anthropic, Gemini, Vertex 프로토콜 적응 내장.
- **토큰 마켓** — 미사용 구독 할당량을 클라이언트 내에서 주 단위로 공유(내 구독 / Provider 수익).

---

## 개요

SeasAGI는 세 개의 하위 프로젝트로 구성된 계층형 AI 게이트웨이 플랫폼입니다:

| 하위 프로젝트 | 라이선스 | 빌드 | 설명 |
|-------------|---------|------|-------------|
| `SeasAGI-Client/` | **GPL 3.0** 완전 오픈소스 | [![Build status](https://ci.appveyor.com/api/projects/status/github/SeasX/SeasAGI?svg=true)](https://ci.appveyor.com/project/SeasX/SeasAGI) | 네이티브 데스크톱 클라이언트 (Wails + Go + React), 로컬 통합 게이트웨이, API Keys 절대 업로드 안 함 |
| `SeasAGI-Server/` | **AGPL 3.0** 오픈소스 자체 호스팅 가능 | [![Build status](https://ci.appveyor.com/api/projects/status/github/SeasX/SeasAGI?svg=true)](https://ci.appveyor.com/project/SeasX/SeasAGI) | 커뮤니티 에디션 클라우드 제어 평면: 인증 / 채널 / Provider 리소스 풀 / 모델 카탈로그 / Combo CRUD / 사용량 / 임베디드 관리자 대시보드 / 기본 릴레이 포워딩 |
| `SeasAGI-Server-Enterprise/` | 폐쇄소스 | — | 엔터프라이즈 에디션 클라우드, 멀티 테넌트 거버넌스 / Combo 거버넌스 승인 / 관리자 대시보드 포함. [엔터프라이즈 README](SeasAGI-Server-Enterprise/README.md) 참조 |

클라이언트는 **독립 실행**이 가능합니다 — 서버 없이도 모든 로컬 게이트웨이 기능이 작동합니다. 클라우드는 원격 가속 채널, 사용량 동기화, 팀 협업 및 엔터프라이즈 거버넌스를 제공하는 선택적 부가 서비스입니다.

---

## 핵심 기능

### 클라이언트 (SeasAGI-Client)

| 기능 | 설명 |
|------------|-------------|
| **통합 API 게이트웨이** | 로컬 `localhost:4318`, OpenAI 호환, 모든 API 클라이언트의 Base URL을 원활하게 교체 가능 |
| **적응형 지능 라우팅** | Fallback / Round-Robin / Sticky 전략, Combo 단계 체인 오케스트레이션 (주 → 백업 → 최후 수단) |
| **세션 고착성** | SHA1 해시 기반 세션→단계 매핑, 30분 TTL, 대화 중 모델 전환 방지 |
| **동적 429 페널티 저하** | PenaltyManager, 429 +3 (상한 10), 성공 -1, 2분 자연 감쇠 |
| **비용 최적화 엔진** | 모델별/채널별 그룹 분석 + 작업 유형 차별화 제안 + 4가지 빠른 전략 원클릭 프리셋 |
| **18개 실행자 + 6개 변환기** | OpenAI / Azure / Anthropic / Gemini / DeepSeek / Grok / Mistral / OpenRouter / Vertex / Ollama / 智谱 GLM / Kimi / MiniMax / MiMo / 豆包 / 混元 / 通义 / Relay + 자동 프로토콜 적응 |
| **전체 체인 관측 가능성** | 오류 분류 분포 / 요청 타임라인 / 링크 진단 / Recharts 시각화 / 비용 추정 |
| **자동 상태 확인 & 장애 허용** | Key 상태 확인 (5분 프로브 + 자동 비활성화) + Key별 Cooldown + 서킷 브레이커 + 지수 백오프 |
| **로컬 우선 · 프라이버시 보안** | API Keys는 Keychain에만 저장, 상수 시간 비교로 타이밍 공격 방지, 요청은 Provider로 직접 전송 |
| **Combo 최적화 워크벤치** | 내 계획 / 최적화 제안 / 템플릿 센터 / 실행 분석 — 4개 탭, Combo 드래그앤드롱 정렬 |
| **토큰 마켓** | 미사용 구독 할당량을 주 단위로 공유: 모델별 단가 + 주간 할당량, 용량 슬롯 공유, 플랫폼 선수금 + 주간 정산(5% 중계 서비스 수수료), 네이티브 프로토콜 전달(OpenAI Chat / Anthropic / Responses / Gemini), 업스트림 usage 계측, 위약 환불 및 분쟁 처리. A 측 노드 모드로 OAuth 자격 증명은 로컬에 보관 |
| **Playground 즉시 테스트** | 내장 채팅 테스트 UI, Combo 선택기 + 실행 체인 시각화 + 단계 Fallback 상태 |
| **i18n** | 중국어 / 영어 / 일본어 / 한국어 |

### 서버 커뮤니티 에디션 (SeasAGI-Server)

| 기능 | 설명 |
|------------|-------------|
| 기본 인증 | 로그인 / 회원가입 / 토큰 갱신 (bcrypt + JWT HS256) |
| 기본 채널 관리 | 플랫폼 채널 CRUD, API Keys AES-256-GCM 암호화 |
| Provider 리소스 풀 | 채널별 API Key / 리전 / 환경 리소스, 상태 + 가중치 + 우선순위 선택 |
| 모델 카탈로그 | 모델 메타데이터 (컨텍스트 창 / 가격 / 모달리티)를 `model-catalog.yaml`에서 로드 |
| 기본 Combo | 사용자 수준 Combo CRUD + 공식 템플릿 가져오기 |
| 기본 사용량 통계 | 사용자 사용량, 모델별/채널별 그룹화, 타임라인, 오류 분포 |
| 기본 테넌트 관리 | 멤버, 초대 링크, 커스텀 채널 동기화, 설정 스냅샷 |
| 임베디드 관리자 대시보드 | `/admin` SPA — 대시보드 / 사용자 / 사용량 / 릴레이 게이트웨이 / 채널 / Combo / 토큰 마켓 |
| SQLite 백업 | 온라인 백업 (`VACUUM INTO`) / SHA-256 검증 / 복원 |
| 기본 관리자 API | 사용자 / 계획 / 채널 / Combo / 릴레이 게이트웨이 관리 |
| i18n | zh-CN / en / ja / ko |
| 릴레이 기본 포워딩 | 요청 통과, 상태 확인, 속도 제한, 추적, 모델 카탈로그 |

---

## 아키텍처 개요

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

## 오픈소스 / 폐쇄소스 경계

| 구성 요소 | 라이선스 | 오픈소스 범위 |
|-----------|---------|-------------------|
| `SeasAGI-Client/` | **GPL 3.0** | 완전 오픈소스, 로컬 게이트웨이, Provider 실행자, 라우팅 전략, 보안 모듈, 프론트엔드 UI 포함 |
| `SeasAGI-Server/` | **AGPL 3.0** | 커뮤니티 에디션 오픈소스, 기본 제어 평면 + 기본 릴레이, 자체 호스팅 가능 |
| `SeasAGI-Server-Enterprise/` | **폐쇄소스 (BSL / EULA)** | 엔터프라이즈 에디션, 결제, 멀티 테넌트 거버넌스, Combo 거버넌스, 관리자 대시보드 포함 |

---

## 저장소 구조

```text
SeasAGI/
├── SeasAGI-Client/                오픈소스 클라이언트 (GPL 3.0)
│   ├── src-app/                    Wails 메인 소스 (Go + React)
│   ├── scripts/                    빌드 스크립트
│   └── homebrew/                   Homebrew 배포 포뮬러
├── SeasAGI-Server/                오픈소스 서버 커뮤니티 에디션 (AGPL 3.0)
│   ├── platform-api/               커뮤니티 제어 평면
│   ├── relay-gateway/              커뮤니티 릴레이 데이터 평면
│   ├── src-admin/                  관리자 대시보드 프론트엔드 (7개 페이지)
│   ├── data/                       모델 카탈로그 (model-catalog.yaml)
│   ├── locales/                    i18n 언어 파일 (zh-CN/en/ja/ko)
│   ├── deploy/                     배포 스크립트 + systemd + nginx
│   └── scripts/                    빌드 스크립트
├── src-web/                       공식 웹사이트 (정적 HTML)
│   ├── index.html                  랜딩 페이지
│   └── assets/                     아이콘 및 이미지
├── test-all.sh                    전체 테스트 스위트 엔트리
├── test-client.sh                 클라이언트 테스트
├── test-server.sh                 서버 테스트
├── SeasAGI.v5.md                  한 페이지 요약
```

---

## 서버 자체 호스팅 (선택, 고급)

데스크톱 클라이언트만 사용한다면 이 섹션은 건너뛰어도 됩니다. 원격 채널, 사용량 동기화, 팀 거버넌스가 필요할 때만 사용하세요.

### 서버 커뮤니티 에디션 자체 호스팅

```bash
# 빌드
bash SeasAGI-Server/scripts/build.sh

# Linux 서버에 설치 (root 권한 필요)
sudo bash SeasAGI-Server/deploy/install.sh

# 환경 변수 구성
vi /etc/seasagi/platform-api.env
# relay-gateway.env도 함께 편집: 공유 JWT 시크릿을 동일하게 설정

# 서비스 시작
sudo systemctl enable --now seasagi-platform-api
sudo systemctl enable --now seasagi-relay-gateway
```

#### 필수 환경 변수

프로덕션 모드(`GIN_MODE=release`)에서는 필수 시크릿이 없거나 `change-me*` 플레이스홀더로 남아 있으면 서버가 시작을 거부합니다. 커뮤니티 에디션은 `JWT_SECRET`, `JWT_REFRESH_SECRET`, `ADMIN_SECRET`, `SEASAGI_DATA_KEY`를 강제하고, 엔터프라이즈 에디션은 추가로 `INTERNAL_API_TOKEN`, `SEASAGI_SNAPSHOT_KEY`, `SEASAGI_MARKET_SIGNING_KEY`를 강제합니다. 각 시크릿은 `openssl rand -hex 32`로 생성할 수 있습니다(`SEASAGI_DATA_KEY`는 32바이트 임의 문자열). 개발 모드(`GIN_MODE=debug` 또는 명시적 `SEASAGI_ALLOW_DEV_SECRETS=1`)에서만 임시 시크릿을 자동 보완합니다.

함께 설정:

- `CORS_ALLOWED_ORIGINS`: 쉼표 구분·정확 일치. 기본값은 루프백만이며 프로덕션에서는 `*`를 거부합니다.
- `MAX_REQUEST_BODY_BYTES`(platform-api, 기본 `8388608` = 8MB)와 `RELAY_MAX_REQUEST_BODY_BYTES`(relay-gateway, 기본 `67108864` = 64MB).
- `TRACE_RETENTION_DAYS`(기본 `30`, `<=0`이면 정리 비활성)와 `TRACE_PURGE_INTERVAL_HOURS`(기본 `6`). 시작 시 한 번 정리한 뒤 주기적으로 실행합니다.

#### 시작 후 자체 점검

```bash
# 1) 헬스 체크
curl -fsS http://127.0.0.1:9318/healthz

# 2) 관리 API가 익명 접근을 거부 (401 예상)
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:9318/api/v1/admin/users

# 3) 화이트리스트에 없는 Origin의 교차 출처 프리플라이트 거부
#    (응답에 Access-Control-Allow-Origin 헤더가 없어야 함)
curl -s -D - -o /dev/null -X OPTIONS \
  -H 'Origin: https://evil.example' \
  -H 'Access-Control-Request-Method: POST' \
  http://127.0.0.1:9318/api/v1/auth/login | grep -i '^access-control-allow-origin'
```

---

## 빌드

### 원클릭 빌드 (모든 에디션)

```bash
# 클라이언트 + 서버 커뮤니티 + 서버 엔터프라이즈 빌드
bash ./build-all.sh

# 멀티 플랫폼 클라이언트
bash ./build-all.sh --platform darwin/amd64,darwin/arm64,linux/amd64
```

### 개별 빌드

```bash
# 클라이언트
bash SeasAGI-Client/scripts/build.sh

# 서버 커뮤니티 에디션
bash SeasAGI-Server/scripts/build.sh

# 서버 엔터프라이즈 에디션
bash SeasAGI-Server-Enterprise/scripts/build.sh
```

### 빌드 산출물

| 산출물 | 경로 |
|----------|------|
| 클라이언트 앱 | `SeasAGI-Client/src-app/build/bin/` |
| 클라이언트 DMG | `SeasAGI-Client/build/` |
| 서버 커뮤니티 바이너리 | `SeasAGI-Server/build/` |
| 서버 엔터프라이즈 바이너리 | `SeasAGI-Server-Enterprise/build/` |

---

## 기술 스택

| 계층 | 기술 |
|-------|------------|
| 프론트엔드 | React + TypeScript + Vite + Zustand + @dnd-kit + Zod + Recharts |
| 데스크톱 프레임워크 | Wails v2 (Go + WebView) |
| 클라이언트 백엔드 | Go (로컬 게이트웨이 / 라우팅 엔진 / 비용 최적화 / Provider 실행자) |
| 서버 프레임워크 | Go + Gin |
| 데이터베이스 | SQLite |
| 배포 | systemd + nginx |
| 클라이언트 배포 | Homebrew Cask / DMG / 바이너리 |

---

## 문서

- [한 페이지 요약](SeasAGI.v5.md)
- [시스템 아키텍처 설계 문서](web-docs/系统架构设计文档.v5.md)
- [오픈소스 분석](开源分析.md)
- [클라이언트 README](SeasAGI-Client/README.md)
- [서버 커뮤니티 README](SeasAGI-Server/README.md)
- [서버 엔터프라이즈 README](SeasAGI-Server-Enterprise/README.md)

---

## 라이선스

- `SeasAGI-Client/` — **GPL 3.0**, 완전 오픈소스
- `SeasAGI-Server/` — **AGPL 3.0**, 커뮤니티 에디션 오픈소스 자체 호스팅 가능
- `SeasAGI-Server-Enterprise/` — **폐쇄소스 (BSL / EULA)**, 상업 배포용

---

## 커뮤니티

- [GitHub Issues](https://github.com/SeasX/SeasAGI/issues) — 버그 신고 / 제안 제출
- [GitHub Releases](https://github.com/SeasX/SeasAGI/releases) — 최신 버전 다운로드

---
