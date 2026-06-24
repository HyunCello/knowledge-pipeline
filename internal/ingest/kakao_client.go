package ingest

import (
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	_ "github.com/mutecomm/go-sqlcipher" // registers "sqlite3" driver
	"database/sql"
)

// --- Constants ---

const (
	kakaoPBKDF2Rounds = 100_000
	kakaoPBKDF2DkLen  = 128
)

// --- Data types ---

// KakaoMessage represents a single chat message from the KakaoTalk DB.
type KakaoMessage struct {
	ChatID           string // chatId (i64 → string)
	LogID            string // logId (i64 → string)
	MessageID        string // "{chatId}-{logId}"
	AuthorID         string // authorId (i64 → string)
	Text             string // message body
	SentAt           int64  // epoch seconds
	MessageType      string // "text" if type==1, else "type_N"
	Supplement       string // supplement JSON (nullable)
	ReplyToMessageID string // parsed from supplement, "{chatId}-{parentLogId}"
}

// KakaoChatRoom represents a chat room from NTChatRoom.
type KakaoChatRoom struct {
	ChatID   string
	ChatName string
	ChatType string // "direct" | "group"
}

// KakaoUser represents a user from NTUser.
type KakaoUser struct {
	UserID   string
	Nickname string // friendNickName > displayName > nickName
}

// KakaoReaderOutput holds the result of reading all KakaoTalk DBs.
type KakaoReaderOutput struct {
	Chats    []KakaoChatRoom
	Messages []KakaoMessage
	Users    map[string]string // userID → nickname
}

// --- Key derivation (port of katok derive.rs) ---

// hashedDeviceUUID computes base64( sha1(uuid) ++ sha256(uuid) ).
func hashedDeviceUUID(uuid string) string {
	sha1sum := sha1.Sum([]byte(uuid))
	sha256sum := sha256.Sum256([]byte(uuid))
	combined := make([]byte, 0, 20+32)
	combined = append(combined, sha1sum[:]...)
	combined = append(combined, sha256sum[:]...)
	return base64.StdEncoding.EncodeToString(combined)
}

func reverseASCII(s string) string {
	runes := []rune(s)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	return string(runes)
}

// hexLower encodes bytes to lowercase hex string.
func hexLower(b []byte) string {
	return hex.EncodeToString(b)
}

// pbkdf2SHA256 derives a key using PBKDF2 with HMAC-SHA256.
func pbkdf2SHA256(password, salt []byte) []byte {
	// Use golang.org/x/crypto/pbkdf2
	return pbkdf2Key(password, salt, kakaoPBKDF2Rounds, kakaoPBKDF2DkLen, sha256.New)
}

// SecureKey derives the 256-lowercase-hex SQLCipher passphrase for (userID, uuid).
func SecureKey(userID int64, uuid string) string {
	hashed := hashedDeviceUUID(uuid)
	userIDStr := strconv.FormatInt(userID, 10)

	parts := []string{
		"A",
		hashed,
		"|",
		"F",
		uuid[0:5],
		"H",
		userIDStr,
		"|",
		uuid[7:],
	}
	joined := strings.Join(parts, "F")
	hawawa := reverseASCII(joined)

	saltStart := int(float64(len(uuid)) * 0.3)
	salt := uuid[saltStart:]

	derived := pbkdf2SHA256([]byte(hawawa), []byte(salt))
	return hexLower(derived)
}

// DatabaseName derives the 78-hex DB filename for (userID, uuid).
func DatabaseName(userID int64, uuid string) string {
	reversedUUID := reverseASCII(uuid)
	userIDStr := strconv.FormatInt(userID, 10)

	parts := []string{
		".",
		"F",
		userIDStr,
		"A",
		"F",
		reversedUUID,
		".",
		"|",
	}
	hawawa := strings.Join(parts, ".")

	salt := reverseASCII(hashedDeviceUUID(uuid))
	derived := pbkdf2SHA256([]byte(hawawa), []byte(salt))
	hex := hexLower(derived)
	return hex[28 : 28+78]
}

// --- Auth resolution (port of katok auth.rs) ---

// PlatformUUID returns the IOPlatformUUID via ioreg.
func PlatformUUID() (string, error) {
	cmd := exec.Command("/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice")
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("ioreg: %w", err)
	}
	return extractPlatformUUID(string(output))
}

func extractPlatformUUID(ioregOutput string) (string, error) {
	needle := `"IOPlatformUUID" = "`
	start := strings.Index(ioregOutput, needle)
	if start == -1 {
		return "", fmt.Errorf("IOPlatformUUID not found")
	}
	start += len(needle)
	rest := ioregOutput[start:]
	end := strings.Index(rest, `"`)
	if end == -1 {
		return "", fmt.Errorf("malformed IOPlatformUUID")
	}
	uuid := rest[:end]
	if len(uuid) != 36 {
		return "", fmt.Errorf("invalid UUID length: %d", len(uuid))
	}
	return uuid, nil
}

// ContainerDir returns the KakaoTalk container directory path.
func ContainerDir(homeDir string) string {
	return filepath.Join(homeDir, "Library", "Containers", "com.kakao.KakaoTalkMac",
		"Data", "Library", "Application Support", "com.kakao.KakaoTalkMac")
}

var hexDBNameRegex = regexp.MustCompile(`^[0-9a-f]{78}(\.db)?$`)

// DiscoverDatabaseFiles finds all KakaoTalk DB files in the container dir.
func DiscoverDatabaseFiles(containerDir string) []string {
	entries, err := os.ReadDir(containerDir)
	if err != nil {
		return nil
	}
	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if hexDBNameRegex.MatchString(name) {
			files = append(files, filepath.Join(containerDir, name))
		}
	}
	sort.Strings(files)
	return files
}

// PreferencePaths returns KakaoTalk preference plist paths.
func PreferencePaths(homeDir string) []string {
	var paths []string

	// Container preferences
	prefDir := filepath.Join(homeDir, "Library", "Containers", "com.kakao.KakaoTalkMac",
		"Data", "Library", "Preferences")
	if entries, err := os.ReadDir(prefDir); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, "com.kakao.KakaoTalkMac") && strings.HasSuffix(name, ".plist") {
				paths = append(paths, filepath.Join(prefDir, name))
			}
		}
	}

	// Global preference
	global := filepath.Join(homeDir, "Library", "Preferences", "com.kakao.KakaoTalkMac.plist")
	if _, err := os.Stat(global); err == nil {
		found := false
		for _, p := range paths {
			if p == global {
				found = true
				break
			}
		}
		if !found {
			paths = append(paths, global)
		}
	}

	sort.Strings(paths)
	return paths
}

// ResolveAuth resolves (userID, uuid) from plist preferences.
// Returns the first userID that successfully opens a DB.
func ResolveAuth(homeDir string) (userID int64, uuid string, dbFiles []string, err error) {
	container := ContainerDir(homeDir)
	allDBs := DiscoverDatabaseFiles(container)
	if len(allDBs) == 0 {
		return 0, "", nil, fmt.Errorf("no KakaoTalk database files found in %s", container)
	}

	uuid, err = PlatformUUID()
	if err != nil {
		return 0, "", nil, fmt.Errorf("platform uuid: %w", err)
	}

	// Try plist-based user_id resolution
	candidates := readPlistUserIDs(homeDir)
	for _, uid := range candidates {
		key := SecureKey(uid, uuid)
		openable := probeDBs(allDBs, key)
		if len(openable) > 0 {
			log.Printf("[kakao] Auth resolved: user_id=%d, %d DB files openable", uid, len(openable))
			return uid, uuid, openable, nil
		}
	}

	// Try SHA-512 brute force as last resort
	if hash := readActiveAccountHash(homeDir); hash != "" {
		log.Printf("[kakao] Attempting SHA-512 user_id recovery...")
		if uid := recoverUserIDSHA512(hash, 1_000_000_000); uid > 0 {
			key := SecureKey(uid, uuid)
			openable := probeDBs(allDBs, key)
			if len(openable) > 0 {
				log.Printf("[kakao] SHA-512 recovery succeeded: user_id=%d", uid)
				return uid, uuid, openable, nil
			}
		}
	}

	return 0, "", nil, fmt.Errorf("could not resolve KakaoTalk auth (tried %d plist candidates + SHA-512 recovery)", len(candidates))
}

// readPlistUserIDs extracts candidate user IDs from preference plists.
func readPlistUserIDs(homeDir string) []int64 {
	paths := PreferencePaths(homeDir)
	var candidates []int64
	seen := make(map[int64]bool)

	directKeys := []string{"userId", "user_id", "KAKAO_USER_ID", "userID"}

	for _, path := range paths {
		xml, err := plutilConvert(path)
		if err != nil {
			continue
		}
		// Scan for direct keys
		scanPlistXML(xml, directKeys, &candidates, seen)
		// Scan AlertKakaoIDsList array
		scanAlertKakaoIDs(xml, &candidates, seen)
	}

	sort.Slice(candidates, func(i, j int) bool { return candidates[i] < candidates[j] })
	return candidates
}

func plutilConvert(path string) (string, error) {
	cmd := exec.Command("/usr/bin/plutil", "-convert", "xml1", "-o", "-", path)
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(output), nil
}

func scanPlistXML(xml string, directKeys []string, candidates *[]int64, seen map[int64]bool) {
	fragments := strings.Split(xml, "<")
	pendingKey := ""

	for _, raw := range fragments {
		end := strings.Index(raw, ">")
		if end == -1 {
			continue
		}
		tag := raw[:end]
		body := strings.TrimSpace(raw[end+1:])

		if tag == "key" {
			pendingKey = body
			continue
		}
		if tag == "/key" {
			continue
		}

		if pendingKey != "" {
			for _, dk := range directKeys {
				if pendingKey == dk {
					if v, err := strconv.ParseInt(body, 10, 64); err == nil && v > 0 && !seen[v] {
						*candidates = append(*candidates, v)
						seen[v] = true
					}
					break
				}
			}
			pendingKey = ""
		}
	}
}

func scanAlertKakaoIDs(xml string, candidates *[]int64, seen map[int64]bool) {
	fragments := strings.Split(xml, "<")
	inAlertArray := false

	for _, raw := range fragments {
		end := strings.Index(raw, ">")
		if end == -1 {
			continue
		}
		tag := raw[:end]
		body := strings.TrimSpace(raw[end+1:])

		if tag == "key" && body == "AlertKakaoIDsList" {
			inAlertArray = true
			continue
		}
		if inAlertArray {
			if tag == "/array" {
				inAlertArray = false
				continue
			}
			if tag == "integer" || tag == "real" || tag == "string" {
				if v, err := strconv.ParseInt(body, 10, 64); err == nil && v > 0 && !seen[v] {
					*candidates = append(*candidates, v)
					seen[v] = true
				}
			}
		}
	}
}

// readActiveAccountHash extracts a DESIGNATEDFRIENDSREVISION hash from plists.
func readActiveAccountHash(homeDir string) string {
	paths := PreferencePaths(homeDir)
	prefix := "DESIGNATEDFRIENDSREVISION:"

	for _, path := range paths {
		xml, err := plutilConvert(path)
		if err != nil {
			continue
		}
		fragments := strings.Split(xml, "<")
		pendingKey := ""

		for _, raw := range fragments {
			end := strings.Index(raw, ">")
			if end == -1 {
				continue
			}
			tag := raw[:end]
			body := strings.TrimSpace(raw[end+1:])

			if tag == "key" {
				pendingKey = body
				continue
			}
			if tag == "/key" {
				continue
			}

			if pendingKey != "" {
				if hash, ok := strings.CutPrefix(pendingKey, prefix); ok {
					// Check it's an active account (non-zero value)
					if tag == "true" {
						return hash
					}
					if tag == "integer" || tag == "real" {
						if v, err := strconv.ParseInt(body, 10, 64); err == nil && v != 0 {
							return hash
						}
					}
				}
				pendingKey = ""
			}
		}
	}
	return ""
}

// recoverUserIDSHA512 brute-forces user_id whose sha512(str(user_id)) == targetHash.
func recoverUserIDSHA512(targetHash string, maxUserID int64) int64 {
	if len(targetHash) != 128 {
		return 0
	}
	// Validate lowercase hex
	for _, c := range targetHash {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return 0
		}
	}

	target, err := hex.DecodeString(targetHash)
	if err != nil || len(target) != 64 {
		return 0
	}

	// Sequential scan (no rayon in Go, but this is fast enough for <1B)
	for i := int64(0); i <= maxUserID; i++ {
		digest := sha512.Sum512([]byte(strconv.FormatInt(i, 10)))
		if digestMatch(digest[:], target) {
			return i
		}
	}
	return 0
}

func digestMatch(digest, target []byte) bool {
	if len(digest) != len(target) {
		return false
	}
	for i := range digest {
		if digest[i] != target[i] {
			return false
		}
	}
	return true
}

// --- DB reading (port of katok reader.rs) ---

// probeDBs returns the subset of dbFiles that can be opened with the given key.
func probeDBs(dbFiles []string, key string) []string {
	var openable []string
	for _, path := range dbFiles {
		if probeDatabase(path, key) {
			openable = append(openable, path)
		}
	}
	return openable
}

// probeDatabase opens a DB read-only with the key and checks if schema is readable.
func probeDatabase(path, key string) bool {
	conn, err := openDatabase(path, key)
	if err != nil {
		return false
	}
	defer conn.Close()

	var count int64
	err = conn.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&count)
	if err != nil {
		return false
	}
	return count > 0
}

// openDatabase opens a KakaoTalk SQLCipher DB read-only.
func openDatabase(path, key string) (*sql.DB, error) {
	// SQLCipher: open with query_only=1 to enforce read-only
	conn, err := sql.Open("sqlite3", path+"?mode=ro&query_only=1")
	if err != nil {
		return nil, err
	}

	// Key first, then cipher_compatibility=3 (matches katok recipe)
	pragma := fmt.Sprintf("PRAGMA key = '%s'; PRAGMA cipher_compatibility = 3;", key)
	_, err = conn.Exec(pragma)
	if err != nil {
		conn.Close()
		return nil, err
	}

	// Force a read to verify key correctness
	var count int64
	err = conn.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&count)
	if err != nil {
		conn.Close()
		return nil, err
	}

	return conn, nil
}

// KakaoClient reads from KakaoTalk SQLCipher databases.
type KakaoClient struct {
	dbFiles []string
	key     string
	userID  int64
}

// NewKakaoClient creates a client from resolved auth.
func NewKakaoClient(userID int64, uuid string, dbFiles []string) *KakaoClient {
	key := SecureKey(userID, uuid)
	return &KakaoClient{
		dbFiles: dbFiles,
		key:     key,
		userID:  userID,
	}
}

// ReadDatabases reads all openable DBs, unions and dedups messages by message_id.
func (kc *KakaoClient) ReadDatabases() (*KakaoReaderOutput, error) {
	// Build users map across all DBs first
	users := make(map[string]string)
	var openable []*sql.DB

	for _, path := range kc.dbFiles {
		conn, err := openDatabase(path, kc.key)
		if err != nil {
			log.Printf("[kakao] Skipping unreadable DB: %v", err)
			continue
		}
		openable = append(openable, conn)

		// Load users from this DB
		dbUsers, err := loadUsers(conn)
		if err != nil {
			log.Printf("[kakao] Warning: could not load users from a DB: %v", err)
		} else {
			for uid, name := range dbUsers {
				if _, exists := users[uid]; !exists {
					users[uid] = name
				}
			}
		}
	}

	if len(openable) == 0 {
		return nil, fmt.Errorf("no openable KakaoTalk databases")
	}
	defer func() {
		for _, conn := range openable {
			conn.Close()
		}
	}()

	// Read messages from each DB
	chats := make(map[string]KakaoChatRoom)
	messagesByID := make(map[string]KakaoMessage)

	for _, conn := range openable {
		// Load rooms
		rooms, err := loadRooms(conn)
		if err != nil {
			log.Printf("[kakao] Warning: could not load rooms from a DB: %v", err)
			continue
		}

		// Load messages
		msgs, err := loadMessages(conn, kc.userID, rooms, users)
		if err != nil {
			log.Printf("[kakao] Warning: could not load messages from a DB: %v", err)
			continue
		}

		for _, msg := range msgs {
			// Dedup by message_id
			if _, exists := messagesByID[msg.MessageID]; !exists {
				messagesByID[msg.MessageID] = msg
			}
			// Register chat
			chatID := msg.ChatID
			if _, exists := chats[chatID]; !exists {
				chatName := fmt.Sprintf("chat-%s", chatID)
				chatType := "direct"
				if room, ok := rooms[chatID]; ok {
					chatName = room.ChatName
					chatType = room.ChatType
				}
				chats[chatID] = KakaoChatRoom{
					ChatID:   chatID,
					ChatName: chatName,
					ChatType: chatType,
				}
			}
		}
	}

	// Sort messages by chat_id, then timestamp, then message_id
	var messages []KakaoMessage
	for _, msg := range messagesByID {
		messages = append(messages, msg)
	}
	sort.Slice(messages, func(i, j int) bool {
		if messages[i].ChatID != messages[j].ChatID {
			return messages[i].ChatID < messages[j].ChatID
		}
		if messages[i].SentAt != messages[j].SentAt {
			return messages[i].SentAt < messages[j].SentAt
		}
		return messages[i].MessageID < messages[j].MessageID
	})

	// Sort chats by chat_id
	var chatList []KakaoChatRoom
	for _, chat := range chats {
		chatList = append(chatList, chat)
	}
	sort.Slice(chatList, func(i, j int) bool {
		return chatList[i].ChatID < chatList[j].ChatID
	})

	return &KakaoReaderOutput{
		Chats:    chatList,
		Messages: messages,
		Users:    users,
	}, nil
}

// loadRooms reads NTChatRoom table.
func loadRooms(conn *sql.DB) (map[string]KakaoChatRoom, error) {
	rows, err := conn.Query("SELECT chatId, type, chatName, activeMembersCount, directChatMemberUserId FROM NTChatRoom")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	rooms := make(map[string]KakaoChatRoom)
	for rows.Next() {
		var chatID, roomType, activeMembers, directMember int64
		var chatName sql.NullString
		if err := rows.Scan(&chatID, &roomType, &chatName, &activeMembers, &directMember); err != nil {
			continue
		}

		chatIDStr := strconv.FormatInt(chatID, 10)
		name := chatName.String
		if name == "" {
			name = fmt.Sprintf("chat-%s", chatIDStr)
		}
		chatType := classifyRoom(roomType, directMember, activeMembers)

		if _, exists := rooms[chatIDStr]; !exists {
			rooms[chatIDStr] = KakaoChatRoom{
				ChatID:   chatIDStr,
				ChatName: name,
				ChatType: chatType,
			}
		}
	}
	return rooms, nil
}

func classifyRoom(roomType, directMember, activeMembers int64) string {
	if roomType == 0 || roomType == 2 || directMember > 0 || activeMembers == 2 {
		return "direct"
	}
	return "group"
}

// loadUsers reads NTUser table.
func loadUsers(conn *sql.DB) (map[string]string, error) {
	rows, err := conn.Query("SELECT userId, friendNickName, displayName, nickName FROM NTUser")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	users := make(map[string]string)
	for rows.Next() {
		var userID int64
		var friend, display, nick sql.NullString
		if err := rows.Scan(&userID, &friend, &display, &nick); err != nil {
			continue
		}

		uidStr := strconv.FormatInt(userID, 10)
		name := ""
		if friend.Valid && friend.String != "" {
			name = friend.String
		} else if display.Valid && display.String != "" {
			name = display.String
		} else if nick.Valid && nick.String != "" {
			name = nick.String
		}
		if name != "" {
			if _, exists := users[uidStr]; !exists {
				users[uidStr] = name
			}
		}
	}
	return users, nil
}

// loadMessages reads NTChatMessage table.
func loadMessages(conn *sql.DB, userID int64, rooms map[string]KakaoChatRoom, users map[string]string) ([]KakaoMessage, error) {
	rows, err := conn.Query("SELECT chatId, logId, authorId, type, message, sentAt, supplement FROM NTChatMessage WHERE message IS NOT NULL AND message <> ''")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var messages []KakaoMessage
	for rows.Next() {
		var chatID, logID, authorID, msgType int64
		var text string
		var sentAt float64
		var supplement sql.NullString
		if err := rows.Scan(&chatID, &logID, &authorID, &msgType, &text, &sentAt, &supplement); err != nil {
			continue
		}

		chatIDStr := strconv.FormatInt(chatID, 10)
		logIDStr := strconv.FormatInt(logID, 10)
		authorIDStr := strconv.FormatInt(authorID, 10)
		messageID := fmt.Sprintf("%s-%s", chatIDStr, logIDStr)

		msgTypeStr := "text"
		if msgType != 1 {
			msgTypeStr = fmt.Sprintf("type_%d", msgType)
		}

		// Parse reply parent from supplement
		replyTo := ""
		if supplement.Valid && supplement.String != "" {
			if parentLogID := replyParentLogID(supplement.String); parentLogID > 0 && parentLogID != logID {
				replyTo = fmt.Sprintf("%s-%d", chatIDStr, parentLogID)
			}
		}

		messages = append(messages, KakaoMessage{
			ChatID:           chatIDStr,
			LogID:            logIDStr,
			MessageID:        messageID,
			AuthorID:         authorIDStr,
			Text:             text,
			SentAt:           int64(sentAt),
			MessageType:      msgTypeStr,
			Supplement:       supplement.String,
			ReplyToMessageID: replyTo,
		})
	}
	return messages, nil
}

// replyParentLogID parses supplement JSON for a reply parent logId.
func replyParentLogID(supplement string) int64 {
	if supplement == "" {
		return 0
	}
	var value map[string]json.RawMessage
	if err := json.Unmarshal([]byte(supplement), &value); err != nil {
		return 0
	}

	replyKeys := []string{"src_logId", "srcLogId", "parentLogId", "src_log_id"}
	containerKeys := []string{"reply", "src", "origin", "parent"}

	// Try containers first
	for _, container := range containerKeys {
		if raw, ok := value[container]; ok {
			var inner map[string]json.RawMessage
			if err := json.Unmarshal(raw, &inner); err == nil {
				for _, key := range replyKeys {
					if raw, ok := inner[key]; ok {
						if id := coerceLogID(raw); id > 0 {
							return id
						}
					}
				}
			}
		}
	}

	// Try top level
	for _, key := range replyKeys {
		if raw, ok := value[key]; ok {
			if id := coerceLogID(raw); id > 0 {
				return id
			}
		}
	}

	return 0
}

func coerceLogID(raw json.RawMessage) int64 {
	// Try as number
	var num int64
	if err := json.Unmarshal(raw, &num); err == nil {
		return num
	}
	// Try as string
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		str = strings.TrimSpace(str)
		if id, err := strconv.ParseInt(str, 10, 64); err == nil {
			return id
		}
	}
	return 0
}

// pbkdf2Key is a wrapper around golang.org/x/crypto/pbkdf2.
// Defined in a separate file to avoid import cycle issues.
