[🇬🇧 English](README.md) | [🇨🇳 中文](README.zh-CN.md) | [🇯🇵 日本語](README.ja.md) | [🇰🇷 한국어](README.ko.md)

---

# SeasAGI Client

[![Build status](https://ci.appveyor.com/api/projects/status/github/SeasX/SeasAGI?svg=true)](https://ci.appveyor.com/project/SeasX/SeasAGI)
[![macOS](https://img.shields.io/badge/platform-macOS-blue)](https://github.com/SeasX/SeasAGI)
[![Linux](https://img.shields.io/badge/platform-Linux-blue)](https://github.com/SeasX/SeasAGI)
[![Windows](https://img.shields.io/badge/platform-Windows-blue)](https://github.com/SeasX/SeasAGI)
[![License](https://img.shields.io/badge/license-GPL%20v3-green)](LICENSE)

데스크톱 클라이언트 하위 프로젝트로, 데스크톱 메인라인 소스 코드와 클라이언트 빌드 스크립트를 보관합니다.

## 코딩 도구 원클릭 연결 (11종)

> **코딩 도구에서 SeasAGI를 사용하는 가장 빠른 방법입니다.** 클라이언트를 실행하고 왼쪽 메뉴의 "클라이언트 연결"에서 쓰기형은 "원클릭 쓰기", 가이드형은 "파라미터 복사"를 누르면 됩니다. SeasAGI가 올바른 설정을 쓰고 원본 파일을 백업하며, "설정 되돌리기"로 언제든 복원할 수 있습니다. 프록시도, 환경 변수 수정도 필요 없습니다.

### 60초 시작

1. SeasAGI를 실행하고 채널을 하나 이상 활성화합니다.
2. 로컬 게이트웨이를 실행 상태로 둡니다(기본 `http://127.0.0.1:4318`). 브라우저에서 열면 엔드포인트 목록과 `/health`를 볼 수 있습니다.
3. "클라이언트 연결"을 열고, 도구가 Token을 요구하면 "액세스 토큰"에서 복사합니다.
4. 도구를 선택한 뒤 "원클릭 쓰기" 또는 "파라미터 복사"를 실행합니다.

| 도구 | 모드 | 설정 파일 / 진입점 | 핵심 |
|---|---|---|---|
| Claude Code | 쓰기 | `~/.claude/settings.json` | `ANTHROPIC_BASE_URL`은 게이트웨이 **루트**(`/v1` 없음) |
| Codex CLI | 쓰기 | `~/.codex/config.toml` | 관리 블록 + `model_provider = "seasagi"` + `wire_api = "chat"` |
| OpenCode | 쓰기 | `~/.config/opencode/opencode.json` | `@ai-sdk/openai-compatible`; `baseURL`은 `/v1` 포함 |
| GitHub Copilot | 쓰기 | VS Code `User/chatLanguageModels.json` + CLI 환경 변수 | Custom Endpoint / `COPILOT_PROVIDER_*` |
| Hermes Agent | 쓰기 | `~/.hermes/config.yaml` | 단순 `model:` 블록, `provider: openai-api` |
| OpenClaw | 쓰기 | `~/.openclaw/openclaw.json` | `models.providers.seasagi` + 기본 모델 ref |
| WorkBuddy | 쓰기 | `~/.workbuddy-ai/models.json` | 전체 `/v1/chat/completions` URL |
| Cursor | 가이드 | Settings → Models → Override OpenAI Base URL | GUI에 값 붙여넣기 |
| Trae | 가이드 | Settings → Models → Add Model → Custom | OpenAI Chat Completions 선택 |
| Cline | 가이드 | Cline 설정 → API Provider → OpenAI Compatible | Base URL + Key 복사 |
| Qoder | 가이드 | Settings → Models → Add model → Custom | OpenAI Compatible → Chat Completions API |

가이드형은 각 앱의 GUI/암호화 저장소에서 관리되므로 SeasAGI는 파일을 수정하지 않고 Base URL, Key, 모델명만 복사해 줍니다.

### 쓰기 규칙

- **덮어쓰지 않고 병합**: 기존 JSON 필드와 다른 provider를 보존합니다. Codex는 `# >>> SeasAGI >>>` / `# <<< SeasAGI <<<` 관리 블록을, Hermes는 단순한 최상위 `model:` 블록만 교체하며 복잡한 YAML은 거부합니다.
- **자동 백업**: 쓰기 전에 원본 파일을 `<file>.seasagi.bak`으로 복사합니다.
- **안전한 복원**: 쓰기 후 파일을 수정했다면 "설정 되돌리기"는 덮어쓰기를 거부합니다.
- **자격 증명**: Token이 포함된 파일은 `0600`으로 쓰며, Token은 화면으로 반환되지 않습니다.

### 수동 설정

Claude Code(`~/.claude/settings.json`):

```json
{
  "env": {
    "ANTHROPIC_BASE_URL": "http://127.0.0.1:4318",
    "ANTHROPIC_AUTH_TOKEN": "<gateway-token>"
  }
}
```

Codex CLI(`~/.codex/config.toml`), 이후 `export SEASAGI_API_KEY=<gateway-token>` 실행:

```toml
model = "gpt-4o-mini"
model_provider = "seasagi"

[model_providers.seasagi]
name = "SeasAGI"
base_url = "http://127.0.0.1:4318/v1"
env_key = "SEASAGI_API_KEY"
wire_api = "chat"
```

OpenCode(`~/.config/opencode/opencode.json`):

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

### 기타 쓰기형 도구

GitHub Copilot CLI:

```bash
export COPILOT_PROVIDER_TYPE=openai
export COPILOT_PROVIDER_BASE_URL=http://127.0.0.1:4318/v1
export COPILOT_PROVIDER_API_KEY=<gateway-token>
export COPILOT_MODEL=gpt-4o-mini
export COPILOT_PROVIDER_WIRE_API=completions
```

Hermes Agent(`~/.hermes/config.yaml`):

```yaml
model:
  provider: "openai-api"
  default: "gpt-4o-mini"
  base_url: "http://127.0.0.1:4318/v1"
  api_mode: "chat_completions"
  api_key: "<gateway-token>"
```

OpenClaw(`~/.openclaw/openclaw.json`):

```json
{ "models": { "providers": { "seasagi": {
    "baseUrl": "http://127.0.0.1:4318/v1", "apiKey": "<gateway-token>",
    "api": "openai-completions",
    "models": [{ "id": "gpt-4o-mini", "name": "gpt-4o-mini" }] } } },
  "agents": { "defaults": { "model": { "primary": "seasagi/gpt-4o-mini" } } } }
```

WorkBuddy(`~/.workbuddy-ai/models.json`):

```json
{ "models": [{ "id": "seasagi-gpt-4o-mini", "name": "SeasAGI · gpt-4o-mini",
  "vendor": "local", "provider": "openai",
  "url": "http://127.0.0.1:4318/v1/chat/completions",
  "apiKey": "<gateway-token>", "supportsToolCall": true,
  "maxInputTokens": 128000, "maxOutputTokens": 16000 }] }
```

## 디렉토리 구조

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
    ├── oauth_desktop.go
    ├── wails.json
    ├── frontend/
    ├── internal/
    └── build/
```

## 역할

- `src-app`: Wails v2 데스크톱 클라이언트 메인라인 소스 코드
- `src-app/frontend`: React + Vite + TypeScript 프론트엔드 (@dnd-kit 드래그 앤 드롭 + Zod 검증 포함)
- `src-app/internal`: 로컬 게이트웨이, 라우팅, OAuth, 로컬 액세스 토큰, 로깅, 최적화, 사용량 등 Go 모듈
- `scripts/build.sh`: 클라이언트 빌드 진입점, 현재 OS에 따라 자동 분기
- `scripts/build-macos.sh`: macOS 빌드 + DMG 패키징
- `scripts/build-linux.sh`: Linux (Ubuntu/CentOS) 빌드
- `scripts/build-windows.sh`: Windows 빌드
- `scripts/dev.sh`: Wails 로컬 개발 진입점
- `homebrew/seasagi.rb`: macOS Homebrew 배포 formula

## v5 핵심 기능

### 콤보 최적화 워크벤치 (통합 진입점)

좌측 내비게이션이 "콤보 최적화" 단일 진입점으로 통합되었으며, 워크벤치 내부는 4개의 탭으로 구성됩니다:

- **내 솔루션**: 로컬/공식/팀 3계층 Combo 뷰 + 출처 태그 + 클라우드 동기화 (Fetch/Push/Update/Delete)
- **최적화 제안**: 스마트 최적화 다단계 폴백 제안 + 구조 차이 미리보기 + Combo로一键 적용
- **템플릿 센터**: 공식/팀 템플릿 검색, 새로고침, 적용
- **실행 분석**: Combo 히트율/폴백율/평균 시도 횟수 분석 패널

### 모델 레벨 Combo

- Combo는 본질적으로 "장애 폴백 오케스트레이션"입니다: 주 모델 → 예비 모델 → 최후의 모델 (primary/backup/last_resort 3단계 역할 의미)
- 단계 체인 편집 + 드래그 앤 드롭 정렬 (@dnd-kit) + 단계별 channel_id + model 바인딩
- Fallback / Round-Robin 전략 + Sticky Uses 설정
- 클라우드 동기화 완전 지원: `FetchCloudCombos` / `PushCloudCombo` / `UpdateCloudCombo` / `DeleteCloudCombo`
- 로컬 마이그레이터 `migrateModelCombos()`가 자동으로 기존 데이터를 통합 Schema (combo_id/logical_name/display_name/status/source/version)로 보완
- Playground 즉시 테스트: Combo 선택기 + 실행 체인 시각화 + 단계 폴백 상태 표시 (step_role badge)

### 스마트 최적화와 Combo 협업

- 최적화 도구가 다단계 폴백 제안 지원 (primary/backup/last_resort)
- `PreviewComboOptimization` 구조 차이 미리보기 구현 (현재 단계 vs 제안 단계)
- `ApplyComboOptimization` 새 Combo 생성/덮어쓰기 업데이트 지원
- `ApplyRecommendation` 한 번의 클릭으로 Combo 생성 지원
- 추천 유형을 명시적으로 구분: 모델 교체 제안 / 폴백 체인 강화 제안 / 실행 매개변수 제안

### 라우팅 및 전략

- Fallback / Round-Robin / Sticky 세 가지 기본 전략
- Combo 단계 체인 (명시적 channel + model 조합)
- 세션 스티키 라우팅: 첫 번째 user message SHA1 해시 기반 session→step 매핑, 30분 TTL
- 동적 429 페널티 강등: PenaltyManager, 429 발생 시 +3 (최대 10), 성공 시 -1, 2분 자연 감소
- Fallback 정렬 프리셋: intelligence / speed / budget一键 재정렬
- Combo 단계 드래그 앤 드롭 정렬 (@dnd-kit)

### 단계 내 Provider/Channel 후보 풀 (OpenRouter 참조)

- 각 Step이 더 이상 단일 고정 channel만 지원하지 않고, 다중 후보承载 풀을 지원
- 단계 내 정렬 규칙: 안정성/비용/지연 시간/처리량에 따라 자동으로 후보 재정렬
- 요청 레벨 동적 제약: `max_price`, `max_latency_ms`, `data_policy`, `allow_cross_provider_fallback`
- 도구 호출 (tool-calling) 요청은 독립적인 라우팅 전략 사용 (tool success rate가 높은 provider 우선)
- 빠른 전략 별칭: 안정성 우선 / 비용 우선 / 속도 우선 / 도구 우선
- 작업 유형 인식 (task_profile): chat / tools / json / long_context / batch_low_cost 차등 실행

### Provider 및 내결함성

- 18가지 Provider 실행기: OpenAI / Azure / Anthropic / Gemini / DeepSeek / Grok / Mistral / OpenRouter / Vertex / Ollama / 智谱 GLM / Kimi / MiniMax / MiMo / 豆包 / 混元 / 通义 / Relay
- 6가지 형식 변환: OpenAI Chat / OpenAI Responses / Anthropic / Gemini / Vertex AI / Passthrough
- 다중 Key 순환 + 지수 백오프 + 차단기 + 7가지 오류 규칙
- Key 상태 확인: HealthChecker, 5분 간격 정기 탐지, 연속 3회 실패 시 자동으로 unhealthy 표시
- Key 레벨 Cooldown: CooldownManager, per-key 120s TTL, 429 발생 시 쿨다운 설정
- Provider 레벨 상태 점수가 런타임 정렬 결정에 참여
- 엔터프라이즈 BYOK / 플랫폼 공유 용량 이중 레이어 폴백 전략
- 멀티모달 콘텐츠 평탄화: text-only array content 자동으로 string 병합

### Combo 런타임 계측 및 지표

- `ComboRouteMetrics`: 요청 횟수 / 폴백 횟수 / Step1 히트율 / 마지막 단계 히트율
- `step_role`이 RouteStep 로그에 전파됨 (primary/backup/last_resort)
- `GetComboRouteMetrics`가 프론트엔드에 노출됨
- `ExecAnalysisPage` 히트율 개요 막대 그래프 + 평균 시도 횟수 + Combo 상세 패널 표시

### 보안

- Keychain 통합 안전 저장
- 상수 시간 Key 비교 (crypto/subtle.ConstantTimeCompare)
- Zod 프론트엔드 폼 검증
- 터널 원격 액세스 (Cloudflare Tunnel + Tailscale Funnel)
- OAuth 2.0 PKCE (4개 Provider + Token 자동 갱신)
- 클라우드 동기화 무결성: 원격 구성 파일은 HMAC-SHA256 서명 봉투입니다. `SEASAGI_SYNC_HMAC_KEY`(여러 기기에서 동일)를 설정하거나 클라이언트가 생성해 시스템 보안 저장소에 보관합니다. 키가 없거나 서명 검증에 실패하면 클라이언트는 원격 파일 적용을 거부합니다(fail-closed). 서명되지 않은 이전 형식의 원격 파일은 더 이상 가져올 수 없습니다.
- 신뢰 경계: 요청 봉투(envelope)는 전송 기밀성만 제공하며(TLS가 동일한 목표를 이미 충족) 인증 경계가 아닙니다. 기기 바인딩은 표시/감사 단서일 뿐이며 `device_id`는 클라이언트가 생성하므로 시트나 체험 제한에 사용할 수 없습니다. 권한 부여, 과금, 할당량, 모델 범위, 정산 주기는 항상 서버가 결정하며 클라이언트 제공 필드는 신뢰할 수 없는 입력으로 취급합니다.

### MITM 프록시 — 원클릭 API 트래픽 하이재킹

- **원클릭 토글**: 설정 페이지 → MITM 탭에서 원클릭으로 시작/중지, 수동 인증서 설정 불필요
- **자동 CA 신뢰**: 루트 CA를 자동 생성하여 macOS/Linux/Windows 시스템 신뢰 체인에 설치, 도메인별 동적 인증서 발행 (23h TTL 캐시)
- **시스템 프록시 통합**: OS 수준 HTTP/HTTPS 프록시를 자동 설정하여 일치하는 모든 트래픽을 투명하게 하이재킹
- **도메인 화이트리스트**: 하이재킹 대상 API 도메인 구성 가능 (기본값: OpenAI, Anthropic, Gemini, DeepSeek, Grok, OpenRouter), 런타임에 동적 추가/제거
- **연결성 확인**: 도메인별「테스트」버튼으로 하이재킹 상태, 도달성, 지연 시간을 원클릭 검증
- **로컬 게이트웨이 라우팅**: 하이재킹된 HTTPS 트래픽이 로컬 SeasAGI 게이트웨이로 투명 전달되어 통합 라우팅, 최적화, 관측성 실현
- **실시간 하이재킹 로그**: 최근 20개 하이재킹 요청의 실시간 테이블 (메서드, 도메인, 경로, 상태 코드, 지연), 3초마다 자동 새로고침
- **CLI 호환 힌트**: 사용자 Shell(bash/zsh/fish/PowerShell/cmd) 자동 감지, 복사 가능한 `export` / `unset` 명령 제공, 시스템 프록시를 읽지 않는 터미널 도구도 지원
- **크래시 복구**: 재시작 시 잔류 시스템 프록시 자동 정리, 헬스 프로브 goroutine이 프록시 이상 감지 시 자동 중지
- **패스스루 안전성**: 비일치 도메인은 투명 터널 전달, 60초 타임아웃 보호로 일반 인터넷 사용에 영향 없음

#### 알려진 제한 (가로채지 않음)

원클릭 하이재킹은 시스템 프록시(TCP 기반 HTTP/HTTPS)와 로컬 CA에 기반합니다. 다음 트래픽은 객관적인 사각지대로 모니터링이나 거버넌스가 불가능합니다:

- **HTTP/3 (QUIC / UDP 443)**: 시스템 프록시는 TCP만 처리하므로 UDP 기반 트래픽은 가로채지 않습니다
- **h2 / gRPC 장기 연결**: 표준 HTTP/HTTPS 요청만 파싱·거버넌스하며, gRPC 등 바이너리 장기 연결은 재작성되지 않습니다
- **인증서 고정(Certificate Pinning) 클라이언트**: 내부적으로 인증서 검증을 수행하는 앱은 로컬 CA를 거부하여 MITM을 우회합니다
- **시스템 프록시를 읽지 않는 프로세스**: 자체 네트워크 스택을 갖거나 명시적 프록시를 지정하는 CLI/도구는 환경 변수를 수동으로 설정해야 합니다(「CLI 호환 힌트」 참조)
- **가로채기 도메인 목록 외 트래픽**: 목록에 있는 도메인만 로컬 게이트웨이로 전달됩니다

> WebSocket(ws/wss) 트래픽은 동일한 게이트웨이 메인 경로를 재사용하며 정상적으로 가로채기 및 과금이 가능합니다.

### 사용자 경험

- Playground 즉시 테스트 페이지
- RTK Token 압축 (9가지 출력 유형 자동 감지)
- Caveman 간결 출력 (4가지 스타일)
- Reasoning Content 주입
- MCP 도구 중복 제거
- i18n 다국어 지원 (중국어/영어/일본어/한국어)

## 버전 관리

버전 번호는 단일 파일로 통합 관리되며, 빌드 시 프론트엔드에 주입되고 런타임 시 해당 파일에 의존하지 않습니다.

### 버전 출처

[`scripts/version.txt`](file:///Users/Neeke/data/www/SeasAGI/SeasAGI/SeasAGI-Client/scripts/version.txt) 가 유일한 버전 번호 정의 파일입니다:

```
0.2.7
```

- 버전 번호 업데이트는 이 파일만 수정하면 됩니다.
- 환경 변수 `SEASAGI_VERSION`으로 임시 덮어쓰기 가능 (예: `SEASAGI_VERSION=1.0.0 bash build-all.sh`)

### 빌드 시 주입流程

1. 각 플랫폼 빌드 스크립트 (`build-macos.sh` / `build-linux.sh` / `build-windows.sh`) 시작 시 `scripts/version.txt`를 읽음
2. `export VITE_APP_VERSION="$VERSION"`를 통해 프론트엔드 빌드 환경에 버전 번호 주입
3. Vite 빌드 시, `import.meta.env.VITE_APP_VERSION`이 정적 값으로 컴파일되어 프론트엔드 산출물에 기록됨
4. Wails가 프론트엔드 산출물을 데스크톱 클라이언트 바이너리에 패키징
5. 동일한 버전 번호를 `-ldflags "-X .../internal/buildinfo.Version=$VERSION"`로 Go 측에도 주입하여 "About" 메뉴, `/api/info`, 업데이트 확인이 같은 버전을 표시

### 프론트엔드 표시

클라이언트 인터페이스左上단 Logo 오른쪽에 버전 번호 배지가 표시됩니다:

```
[icon] SeasAGI  v0.2.7
```

구현 위치: [`Layout.tsx`](file:///Users/Neeke/data/www/SeasAGI/SeasAGI/SeasAGI-Client/src-app/frontend/src/components/Layout.tsx) 에서 `import.meta.env.VITE_APP_VERSION`을 사용하여 렌더링.

### 빌드 후 독립성

버전 번호는 빌드 시 이미 정적 값으로 컴파일되어 프론트엔드 산출물에 포함되며, `scripts/version.txt`는 클라이언트에 패키징되지 않습니다. 클라이언트 실행은 해당 파일과 완전히 독립적입니다.

## 자주 사용하는 명령어

```bash
# 클라이언트 개발 모드 시작
bash SeasAGI-Client/scripts/dev.sh

# 현재 플랫폼 클라이언트 컴파일
bash SeasAGI-Client/scripts/build.sh

# 특정 플랫폼 컴파일
bash SeasAGI-Client/scripts/build-macos.sh   # macOS
bash SeasAGI-Client/scripts/build-linux.sh    # Linux (Ubuntu/CentOS)
bash SeasAGI-Client/scripts/build-windows.sh  # Windows
```

## 빌드 산출물

- `SeasAGI-Client/src-app/build/bin/SeasAGI.app`
- `SeasAGI-Client/src-app/build/bin/SeasAGI.exe`
- `SeasAGI-Client/src-app/build/bin/SeasAGI`
- `SeasAGI-Client/build/SeasAGI-<version>.dmg` (macOS 전용)

## Linux 의존성

Ubuntu/Debian:
```bash
sudo apt install libgtk-3-dev libwebkit2gtk-4.0-dev build-essential
```

CentOS/RHEL:
```bash
sudo yum install gtk3-devel webkit2gtk3-devel
```