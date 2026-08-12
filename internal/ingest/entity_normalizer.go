package ingest

import (
	"strings"
	"unicode"

	"github.com/google/uuid"
)

// entityNamespace is the UUID namespace for deterministic non-person entity IDs.
// Used when the resolver can't find a canonical ID — we normalize the entity name
// and generate a deterministic UUID so that "앨리스 4.1", "앨리스4.1", "Alice 4.1"
// all map to the same node.
var entityNamespace = uuid.MustParse("6ba7b813-9dad-11d1-80b4-00c04fd430c8")

// koreanEnglishMap maps common Korean tech terms to their English equivalents.
// This is used for entity name normalization — "앨리스" and "Alice" should
// produce the same normalized form.
var koreanEnglishMap = map[string]string{
	"앨리스":  "alice",
	"라이다":  "lidar",
	"보행":   "walking",
	"네비게이션": "navigation",
	"로보컵":  "robocup",
	"강화학습":  "reinforcement_learning",
	"제어":   "control",
	"센서":   "sensor",
	"카메라":  "camera",
	"로봇":   "robot",
	"모터":   "motor",
	"액추에이터": "actuator",
	"시뮬레이션": "simulation",
	"소프트웨어": "software",
	"하드웨어":  "hardware",
	"휴머노이드": "humanoid",
	"이족":   "bipedal",
	"자율주행":  "autonomous_driving",
	"장애물":  "obstacle",
	"경로":   "path",
	"계획":   "planning",
	"추정":   "estimation",
	"지도":   "mapping",
	"위치":   "localization",
	"상태":   "state",
	"데이터":  "data",
	"모델":   "model",
	"학습":   "learning",
	"훈련":   "training",
	"테스트":  "test",
	"검증":   "verification",
	"디버깅":  "debugging",
	"배포":   "deployment",
	"버전":   "version",
	"업데이트":  "update",
	"설정":   "config",
	"파라미터":  "parameter",
	"튜닝":   "tuning",
	"성능":   "performance",
	"평가":   "evaluation",
	"분석":   "analysis",
	"결과":   "result",
	"이슈":   "issue",
	"버그":   "bug",
	"수정":   "fix",
	"개선":   "improvement",
	"최적화":  "optimization",
	"구조":   "structure",
	"아키텍처":  "architecture",
	"프레임워크": "framework",
	"패키지":  "package",
	"모듈":   "module",
	"인터페이스": "interface",
	"통신":   "communication",
	"프로토콜":  "protocol",
	"네트워크":  "network",
	"서버":   "server",
	"클라이언트": "client",
	"데이터베이스": "database",
	"쿼리":   "query",
	"인덱스":  "index",
	"검색":   "search",
	"임베딩":  "embedding",
	"벡터":   "vector",
	"그래프":  "graph",
	"노드":   "node",
	"엣지":   "edge",
	"관계":   "relation",
	"엔티티":  "entity",
	"지식":   "knowledge",
	"추론":   "inference",
	"파이프라인": "pipeline",
	"스트림":  "stream",
	"배치":   "batch",
	"큐":    "queue",
	"스케줄":  "schedule",
	"태스크":  "task",
	"작업":   "work",
	"프로젝트":  "project",
	"팀":    "team",
	"조직":   "organization",
	"회사":   "company",
	"기업":   "enterprise",
	"제품":   "product",
	"서비스":  "service",
	"플랫폼":  "platform",
	"시스템":  "system",
	"환경":   "environment",
	"인프라":  "infrastructure",
	"클라우드":  "cloud",
	"도커":   "docker",
	"컨테이너": "container",
	// 추가: 제품/부품 관련
	"모바일":  "mobile",
	"전원":   "power",
	"어댑터":  "adapter",
	"케이블":  "cable",
	"프레임":  "frame",
	"커버":   "cover",
	"얼굴":   "face",
	"드라이버": "driver",
	"보드":   "board",
	"디스플레이": "display",
	"펌웨어":  "firmware",
	"저장소":  "repository",
	"코드":   "code",
	"저장":   "storage",
	"명령":   "command",
	"실행":   "execution",
	"컴퓨팅":  "computing",
	"유닛":   "unit",
	"유저":   "user",
	"사용자":  "user",
	"관리":   "management",
	"운영":   "operation",
	"모니터링": "monitoring",
	"알림":   "notification",
	"메시지":  "message",
	"대화":   "conversation",
	"채널":   "channel",
	"스레드":  "thread",
	"응답":   "response",
	"요청":   "request",
	"처리":   "processing",
	"변환":   "conversion",
	"정규화":  "normalization",
	"필터":   "filter",
	"추출":   "extraction",
	"생성":   "generation",
	"분류":   "classification",
	"인식":   "recognition",
	"감지":   "detection",
	"측정":   "measurement",
	"계산":   "calculation",
	"오차":   "error",
	"정확도":  "accuracy",
	"정밀도":  "precision",
	"안정성":  "stability",
	"신뢰성":  "reliability",
	"효율성":  "efficiency",
	"호환성":  "compatibility",
	"확장성":  "scalability",
	"보안":   "security",
	"인증":   "authentication",
	"권한":   "authorization",
	"암호화":  "encryption",
	"복호화":  "decryption",
	"키":    "key",
	"토큰":   "token",
	"세션":   "session",
	"연결":   "connection",
	"해제":   "disconnect",
	"재시도":  "retry",
	"타임아웃":  "timeout",
	"지연":   "latency",
	"처리량":  "throughput",
	"대역폭":  "bandwidth",
	"속도":   "speed",
	"주파수":  "frequency",
	"해상도":  "resolution",
	"화각":   "field_of_view",
	"거리":   "distance",
	"각도":   "angle",
	"회전":   "rotation",
	"이동":   "movement",
	"정지":   "stop",
	"시작":   "start",
	"종료":   "end",
	"재생":   "playback",
	"녹화":   "recording",
	"캡처":   "capture",
	"스캔":   "scan",
	"매핑":   "mapping",
	"캘리브레이션": "calibration",
	"보정":   "correction",
	"보정값":  "offset",
	"이미지":  "image",
	"영상":   "video",
	"오디오":  "audio",
	"음성":   "voice",
	"텍스트":  "text",
	"문서":   "document",
	"파일":   "file",
	"폴더":   "folder",
	"링크":   "link",
	"페이지":  "page",
	"사이트":  "site",
	"웹":    "web",
	"앱":    "app",
	"API":  "api",
	"UI":   "ui",
	"UX":   "ux",
	"GUI":  "gui",
	"CLI":  "cli",
	"IDE":  "ide",
	"SDK":  "sdk",
	"ROS":  "ros",
	"URDF": "urdf",
	"SLAM": "slam",
	"MPC":  "mpc",
	"IMU":  "imu",
	"FSR":  "fsr",
	"GPU":  "gpu",
	"CPU":  "cpu",
	"RAM":  "ram",
	"SSD":  "ssd",
	"USB":  "usb",
	"PoE":  "poe",
	"GMSL": "gmsl",
}

// englishKoreanMap is the reverse map for quick lookup.
// Built in init() from koreanEnglishMap.
var englishKoreanMap map[string]string

func init() {
	englishKoreanMap = make(map[string]string)
	for ko, en := range koreanEnglishMap {
		englishKoreanMap[en] = ko
	}
}

// NormalizeEntityName normalizes a non-person entity name for deduplication.
// This is used when the resolver can't find a canonical ID — we normalize
// the name and generate a deterministic UUID so that variants like
// "앨리스 4.1", "앨리스4.1", "Alice 4.1", "alice4.1" all map to the same node.
//
// Normalization steps:
//  1. Trim whitespace, collapse internal whitespace
//  2. Korean → English mapping (앨리스 → alice, 라이다 → lidar, etc.)
//  3. Lowercase
//  4. Remove common suffixes/prefixes that don't change meaning
//  5. Normalize version strings ("4.1" == "4.1.0")
//
// Returns the normalized name. Does NOT change the display name —
// the original name is kept as the node's Name field.
func NormalizeEntityName(name string) string {
	if name == "" {
		return name
	}

	// Step 1: Trim and collapse whitespace
	s := strings.TrimSpace(name)
	// Collapse multiple spaces/tabs into single space
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteRune(' ')
			}
			prevSpace = true
		} else {
			b.WriteRune(r)
			prevSpace = false
		}
	}
	s = b.String()
	s = strings.TrimSpace(s)

	// Step 2: Korean → English word replacement
	// Replace Korean tech terms with English equivalents
	for ko, en := range koreanEnglishMap {
		s = strings.ReplaceAll(s, ko, en)
	}

	// Step 3: Lowercase
	s = strings.ToLower(s)

	// Step 4: Remove spaces around version numbers and dots
	// "alice 4.1" → "alice 4.1" (keep space before version)
	// "alice4.1" → "alice 4.1" (add space if missing)
	// "alice 4.1.0" → "alice 4.1" (strip trailing .0)
	s = normalizeVersionString(s)

	// Step 5: Remove common noise patterns
	// "alice4 main" vs "alice4_main" — normalize underscores to spaces
	s = strings.ReplaceAll(s, "_", " ")
	// Re-collapse whitespace after underscore replacement
	s = collapseSpaces(s)

	return s
}

// normalizeVersionString normalizes version strings in entity names.
// "alice4.1" → "alice 4.1", "alice 4.1.0" → "alice 4.1"
func normalizeVersionString(s string) string {
	// Add space before version number if missing: "alice4.1" → "alice 4.1"
	// Pattern: letter followed by digit
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		if i > 0 && unicode.IsDigit(r) && unicode.IsLetter(runes[i-1]) {
			b.WriteRune(' ')
		}
		b.WriteRune(r)
	}
	s = b.String()

	// Strip trailing ".0" from version numbers: "4.1.0" → "4.1"
	// But keep "4.0" → "4.0" (not "4")
	s = strings.ReplaceAll(s, ".0 ", " ")
	if strings.HasSuffix(s, ".0") && len(s) > 3 {
		// Only strip if there's a decimal point before it: "4.1.0" → "4.1"
		// But "4.0" stays as "4.0"
		dotIdx := strings.LastIndex(s[:len(s)-2], ".")
		if dotIdx > 0 {
			s = s[:len(s)-2]
		}
	}

	return collapseSpaces(s)
}

// collapseSpaces collapses multiple spaces into one and trims.
func collapseSpaces(s string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if r == ' ' {
			if !prevSpace {
				b.WriteRune(' ')
			}
			prevSpace = true
		} else {
			b.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}

// DeterministicEntityID generates a deterministic UUID for a non-person entity
// based on its normalized name. Same normalized name → same UUID.
// This prevents fragmentation: "앨리스 4.1" and "Alice 4.1" produce the same ID.
func DeterministicEntityID(name string) string {
	normalized := NormalizeEntityName(name)
	if normalized == "" {
		return name
	}
	return uuid.NewSHA1(entityNamespace, []byte("entity:"+normalized)).String()
}

// ShouldNormalizeEntity returns true if an entity should be normalized.
// Person entities are handled by the resolver and should NOT be normalized here.
// Channel/DM/MPIM nodes are structured data and should NOT be normalized.
func ShouldNormalizeEntity(entityType string) bool {
	switch entityType {
	case "person", "channel", "dm", "mpim":
		return false
	default:
		return true
	}
}

// looksLikeKoreanPersonName returns true if the name looks like a Korean
// person name (2-3 syllable Hangul name, optionally with a surname).
// This is a heuristic to avoid normalizing person names in edge resolution
// where we don't know the entity type.
func looksLikeKoreanPersonName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	runes := []rune(name)
	// Korean person names are typically 2-3 syllables (given name) or
	// 3-4 syllables (surname + given name). We check 2-5 runes.
	if len(runes) < 2 || len(runes) > 5 {
		return false
	}
	// All runes must be Korean
	for _, r := range runes {
		if r < 0xAC00 || r > 0xD7A3 {
			return false
		}
	}
	return true
}
