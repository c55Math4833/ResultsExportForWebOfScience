package main

import (
	"bufio"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultBatchSize = 1000
	maxRequestRetry  = 5
	minValidFileSize = 100 // bytes
)

// exportFormat 描述一種匯出格式對應的 WoS API 端點與參數。
type exportFormat struct {
	name    string
	url     string
	action  string
	fileOpt string
	ext     string
}

type batchRange struct {
	start int
	end   int
}

var exportFormats = map[string]exportFormat{
	"plain_text": {name: "plain_text", url: "https://www.webofscience.com/api/wosnx/indic/export/saveToFile", action: "saveToFieldTagged", fileOpt: "othersoftware", ext: "txt"},
	"bibtex":     {name: "bibtex", url: "https://www.webofscience.com/api/wosnx/indic/export/saveToFile", action: "saveToBibtex", fileOpt: "othersoftware", ext: "bib"},
	"endnote":    {name: "endnote", url: "https://www.webofscience.com/api/wosnx/indic/endnote/saveToEndnote", action: "saveToRef", fileOpt: "othersoftware", ext: "ciw"},
	"ris":        {name: "ris", url: "https://www.webofscience.com/api/wosnx/indic/export/saveToFile", action: "saveToRIS", fileOpt: "othersoftware", ext: "ris"},
}

var formatAliases = map[string]string{
	"plain_text": "plain_text", "txt": "plain_text",
	"bibtex": "bibtex", "bib": "bibtex",
	"endnote": "endnote", "ciw": "endnote",
	"ris": "ris",
}

// resolveExportFormat 把使用者輸入的 -FORMAT 值（含別名、不分大小寫）轉成對應的 exportFormat。
func resolveExportFormat(raw string) (exportFormat, error) {
	canonical, ok := formatAliases[strings.ToLower(strings.TrimSpace(raw))]
	if !ok {
		return exportFormat{}, fmt.Errorf("invalid -FORMAT value: %s (allowed: plain_text/txt, bibtex/bib, endnote/ciw, ris)", raw)
	}
	return exportFormats[canonical], nil
}

// extractQID 支援直接輸入 QID 或貼上完整的 Web of Science 搜尋結果網址，自動擷取 QID。
func extractQID(input string) string {
	trimmed := strings.TrimSpace(input)
	trimmed = strings.Trim(trimmed, `"'`)
	if idx := strings.Index(trimmed, "/summary/"); idx >= 0 {
		rest := trimmed[idx+len("/summary/"):]
		if end := strings.IndexAny(rest, "/?#("); end >= 0 {
			rest = rest[:end]
		}
		return strings.TrimSpace(rest)
	}
	return trimmed
}

// buildBatches 依總筆數與每批大小產生分批區間（1-based 閉區間）。
func buildBatches(total int, batchSize int) []batchRange {
	if total <= 0 || batchSize <= 0 {
		return nil
	}
	var batches []batchRange
	for start := 1; start <= total; start += batchSize {
		end := start + batchSize - 1
		if end > total {
			end = total
		}
		batches = append(batches, batchRange{start: start, end: end})
	}
	return batches
}

func isRetryableStatus(statusCode int) bool {
	switch statusCode {
	case 429, 502, 503, 504:
		return true
	default:
		return false
	}
}

func buildWOSPayload(parentQid string, start int, end int, format exportFormat) []byte {
	return []byte(fmt.Sprintf(
		`{"parentQid":%s,"sortBy":"relevance","displayTimesCited":"true","displayCitedRefs":"true","product":"UA","colName":"WOS","displayUsageInfo":"true","fileOpt":%s,"action":%s,"markFrom":"%d","markTo":"%d","view":"summary","isRefQuery":"false","locale":"en_US","fieldList":["AUTHORS","TITLE","SOURCE","CONFERENCE_INFO","CITTIMES","ACCESSION_NUM","AUTHORSIDENTIFIERS","ISSN","PMID","ABSTRACT","ADDRS","AFFILIATIONS","DOCTYPE","KEYWORDS","JCR_CATEGORY","SUBJECT_CATEGORY","WOS_EDITIONS","CITREF","CITREFC","USAGEIND","HOT_PAPER","HIGHLY_CITED","FUNDING","PUBINFO","OPEN_ACCESS","PAGEC","SABBR","IDS","LANG"]}`,
		strconv.Quote(parentQid),
		strconv.Quote(format.fileOpt),
		strconv.Quote(format.action),
		start,
		end,
	))
}

func extractJSONStringField(jsonStr string, key string) (string, bool) {
	needle := `"` + key + `"`
	idx := strings.Index(jsonStr, needle)
	if idx < 0 {
		return "", false
	}
	rest := strings.TrimSpace(jsonStr[idx+len(needle):])
	if !strings.HasPrefix(rest, ":") {
		return "", false
	}
	rest = strings.TrimSpace(rest[1:])
	if !strings.HasPrefix(rest, `"`) {
		return "", false
	}
	rest = rest[1:]
	var b strings.Builder
	escaped := false
	for i := 0; i < len(rest); i++ {
		ch := rest[i]
		if escaped {
			b.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			return b.String(), true
		}
		b.WriteByte(ch)
	}
	return "", false
}

func extractJSONErrorMessage(body []byte) (string, bool) {
	trimmed := strings.TrimSpace(string(body))
	if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return "", false
	}
	if m, ok := extractJSONStringField(trimmed, "message"); ok && m != "" {
		return m, true
	}
	if m, ok := extractJSONStringField(trimmed, "error"); ok && m != "" {
		return m, true
	}
	return trimmed, true
}

func SendRequestWOS(parentQid string, start int, end int, sid string, format exportFormat) (string, bool) {
	jsonPayload := buildWOSPayload(parentQid, start, end, format)
	headers := map[string]string{
		"User-Agent":     "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:145.0) Gecko/20100101 Firefox/145.0",
		"Accept":         "application/json, text/plain, */*",
		"X-1P-WOS-SID":   sid,
		"Content-Type":   "application/json",
		"Origin":         "https://www.webofscience.com",
		"DNT":            "1",
		"Connection":     "keep-alive",
		"Referer":        "https://www.webofscience.com/wos/woscc/summary/" + parentQid + "/relevance/1(overlay:export/exp)",
		"Sec-Fetch-Dest": "empty",
		"Sec-Fetch-Mode": "cors",
		"Sec-Fetch-Site": "same-origin",
		"Sec-GPC":        "1",
		"TE":             "trailers",
	}

	backoff := 2 * time.Second
	for attempt := 1; attempt <= maxRequestRetry; attempt++ {
		statusCode, body, err := httpPostJSON(format.url, headers, jsonPayload, 60*time.Second)
		if err != nil {
			if attempt < maxRequestRetry {
				fmt.Printf("[%06d_%06d] Request error (%v), retrying (%d/%d) in %v...\n", start, end, err, attempt, maxRequestRetry-1, backoff)
				time.Sleep(backoff)
				backoff = minDuration(backoff*2, 30*time.Second)
				continue
			}
			fmt.Printf("[%06d_%06d] Request error after %d attempts: %v\n", start, end, maxRequestRetry, err)
			return "", false
		}

		if isRetryableStatus(statusCode) {
			if attempt < maxRequestRetry {
				fmt.Printf("[%06d_%06d] Received HTTP %d, retrying (%d/%d) in %v...\n", start, end, statusCode, attempt, maxRequestRetry-1, backoff)
				time.Sleep(backoff)
				backoff = minDuration(backoff*2, 30*time.Second)
				continue
			}
			fmt.Printf("[%06d_%06d] WoS error, HTTP status: %d (after %d attempts)\n", start, end, statusCode, maxRequestRetry)
			return "", false
		}

		if statusCode != 200 {
			fmt.Printf("[%06d_%06d] WoS error, HTTP status: %d\n", start, end, statusCode)
			return "", false
		}

		if msg, isErr := extractJSONErrorMessage(body); isErr {
			fmt.Printf("[%06d_%06d] Invalid QID, WoS response: %s\n", start, end, msg)
			return "", false
		}

		return string(body), true
	}

	return "", false
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func SaveDataAsFile(data string, start int, end int, parentQid string, ext string) (string, error) {
	if data == "" {
		return "", fmt.Errorf("empty data received")
	}
	dirPath := filepath.Join(".", parentQid)
	if err := os.MkdirAll(dirPath, os.ModePerm); err != nil {
		return "", fmt.Errorf("error creating directory: %w", err)
	}
	filePath := filepath.Join(dirPath, fmt.Sprintf("%06d_%06d.%s", start, end, ext))
	if err := os.WriteFile(filePath, []byte(data), 0644); err != nil {
		return "", fmt.Errorf("error saving file: %w", err)
	}
	return filePath, nil
}

func clearScreen() {
	switch runtime.GOOS {
	case "windows":
		cmd := exec.Command("cmd", "/c", "cls")
		cmd.Stdout = os.Stdout
		cmd.Run()
	case "linux", "darwin":
		cmd := exec.Command("clear")
		cmd.Stdout = os.Stdout
		cmd.Run()
	}
}

// isValidExistingFile 檢查已存在的批次檔是否有效（避免空檔或殘缺檔被誤判跳過，同時支援小批次與多格式續傳）。
func isValidExistingFile(filePath string, ext string) bool {
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() || info.Size() < minValidFileSize {
		return false
	}
	if ext == "txt" || ext == "ciw" {
		data, err := os.ReadFile(filePath)
		if err != nil {
			return false
		}
		trimmed := strings.TrimSpace(string(data))
		return strings.HasSuffix(trimmed, "\nEF") || trimmed == "EF"
	}
	return true
}

func extractSIDFromReferrer(referrer string) string {
	idx := strings.Index(referrer, "SID=")
	if idx < 0 {
		return ""
	}
	rest := referrer[idx+4:]
	if end := strings.IndexByte(rest, '&'); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

func GetSID() (string, error) {
	redirectedURL, err := httpGetRedirectURL("http://www.webofknowledge.com/", 30*time.Second)
	if err != nil {
		return "", fmt.Errorf("failed to connect to Web of Science to obtain SID: %w", err)
	}

	parsedURL, err := url.Parse(redirectedURL)
	if err != nil {
		return "", fmt.Errorf("failed to parse redirected URL: %w", err)
	}
	queryParams := parsedURL.Query()

	if sid := extractSIDFromReferrer(queryParams.Get("referrer")); sid != "" {
		fmt.Println("SID from referrer:", sid)
		return sid, nil
	}
	if sid, exists := queryParams["SID"]; exists && len(sid) > 0 && sid[0] != "" {
		fmt.Println("SID from query params:", sid[0])
		return sid[0], nil
	}
	return "", fmt.Errorf("failed to obtain SID from Web of Science; please check your network access to WoS")
}

func fixNullPTLine(line string) string {
	if !strings.HasPrefix(line, "null") {
		return line
	}
	idx := strings.LastIndex(line, "PT ")
	if idx < 0 || idx+3 >= len(line) {
		return line
	}
	suffix := line[idx+3:]
	for i := 0; i < len(suffix); i++ {
		if suffix[i] < 'A' || suffix[i] > 'Z' {
			return line
		}
	}
	return line[idx:]
}

func isSixDigits(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := 0; i < 6; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseBatchFilename(name string) (startStr, endStr, ext string, ok bool) {
	if len(name) != 17 || name[6] != '_' || name[13] != '.' {
		return "", "", "", false
	}
	startStr = name[0:6]
	endStr = name[7:13]
	ext = name[14:]
	if !isSixDigits(startStr) || !isSixDigits(endStr) {
		return "", "", "", false
	}
	switch ext {
	case "txt", "bib", "ciw", "ris":
		return startStr, endStr, ext, true
	default:
		return "", "", "", false
	}
}

// processBatchFile 讀取單一批次檔案並依格式清除重複標頭、結尾與 WoS 異常 null 行。
func processBatchFile(filePath string, ext string, isFirst bool, isLast bool) ([]string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	// 放寬單行緩衝區上限至 10MB，避免超長摘要或作者欄位導致 token too long
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)

	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return lines, nil
	}

	// 非第一個檔案去除開頭 UTF-8 BOM
	if !isFirst {
		lines[0] = strings.TrimPrefix(lines[0], "\ufeff")
	}

	isFieldTagged := ext == "txt" || ext == "ciw"
	if isFieldTagged {
		// 刪除除第一個檔案外之 "FN"、"VR" 標頭行
		if !isFirst && len(lines) >= 2 &&
			strings.HasPrefix(lines[0], "FN ") &&
			strings.HasPrefix(lines[1], "VR ") {
			lines = lines[2:]
		}

		// 刪除除最後一個檔案外結尾的 "EF" 行（容許結尾多餘空白行）
		if !isLast {
			for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
				lines = lines[:len(lines)-1]
			}
			if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "EF" {
				lines = lines[:len(lines)-1]
			}
		}
	}

	// 修正 WoS 匯出異常：刪除只有 "null" 的行，並修復 "null...PT *" 開頭異常
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		if line == "null" {
			continue
		}
		if isFieldTagged {
			line = fixNullPTLine(line)
		}
		cleaned = append(cleaned, line)
	}

	return cleaned, nil
}

// mergeBatchFiles 將指定資料夾中符合副檔名的批次檔合併為單一檔案（T_<start>_<end>.<ext>）。
func mergeBatchFiles(dir string, ext string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("failed to read directory: %w", err)
	}

	var matched []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if _, _, fileExt, ok := parseBatchFilename(name); ok && fileExt == ext {
			matched = append(matched, name)
		}
	}

	if len(matched) == 0 {
		return "", fmt.Errorf("no matching .%s batch files found in %s", ext, dir)
	}

	sort.Strings(matched)
	firstStart, _, _, _ := parseBatchFilename(matched[0])
	_, lastEnd, _, _ := parseBatchFilename(matched[len(matched)-1])
	outputName := fmt.Sprintf("T_%s_%s.%s", firstStart, lastEnd, ext)
	outputPath := filepath.Join(dir, outputName)

	outFile, err := os.Create(outputPath)
	if err != nil {
		return "", fmt.Errorf("failed to create merged file: %w", err)
	}
	defer outFile.Close()

	writer := bufio.NewWriter(outFile)
	for i, name := range matched {
		filePath := filepath.Join(dir, name)
		lines, err := processBatchFile(filePath, ext, i == 0, i == len(matched)-1)
		if err != nil {
			return "", fmt.Errorf("failed to process file %s: %w", filePath, err)
		}
		for _, line := range lines {
			if _, err := writer.WriteString(line + "\n"); err != nil {
				return "", err
			}
		}
	}

	if err := writer.Flush(); err != nil {
		return "", err
	}
	return outputPath, nil
}

// detectMergeExt 自動偵測指定資料夾中的批次檔副檔名（用於 -MERGE_DIR）。
func detectMergeExt(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	extSet := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if _, _, ext, ok := parseBatchFilename(entry.Name()); ok {
			extSet[ext] = true
		}
	}
	var exts []string
	for ext := range extSet {
		exts = append(exts, ext)
	}
	sort.Strings(exts)
	return exts, nil
}

// runExport 執行一次完整的匯出工作（依需要分批、並發下載；超過 1,000 筆全部成功後自動合併），回傳是否全部成功。
func runExport(parentQid string, mark int, maxGoroutines int, format exportFormat) bool {
	if mark <= 0 {
		fmt.Fprintln(os.Stderr, "Error: export quantity must be a positive integer")
		return false
	}
	if mark > 100000 {
		fmt.Println("Warning: Due to Web of Science limitations, records beyond 100,000 cannot be exported.")
	}

	sid, err := GetSID()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return false
	}

	batches := buildBatches(mark, defaultBatchSize)
	totalBatches := len(batches)

	var wg sync.WaitGroup
	var completed int32
	var failedMu sync.Mutex
	var failedBatches []batchRange
	guard := make(chan struct{}, maxGoroutines)

	for _, b := range batches {
		wg.Add(1)
		guard <- struct{}{}
		go func(b batchRange) {
			defer func() {
				<-guard
				wg.Done()
			}()

			filePath := filepath.Join(".", parentQid, fmt.Sprintf("%06d_%06d.%s", b.start, b.end, format.ext))
			if isValidExistingFile(filePath, format.ext) {
				done := atomic.AddInt32(&completed, 1)
				fmt.Printf("[%d/%d] Skipping existing file: %s\n", done, totalBatches, filePath)
				return
			}

			data, ok := SendRequestWOS(parentQid, b.start, b.end, sid, format)
			if !ok {
				done := atomic.AddInt32(&completed, 1)
				fmt.Printf("[%d/%d] Failed batch: %06d_%06d\n", done, totalBatches, b.start, b.end)
				failedMu.Lock()
				failedBatches = append(failedBatches, b)
				failedMu.Unlock()
				return
			}

			savedPath, err := SaveDataAsFile(data, b.start, b.end, parentQid, format.ext)
			done := atomic.AddInt32(&completed, 1)
			if err != nil {
				fmt.Printf("[%d/%d] Save failed (%06d_%06d): %v\n", done, totalBatches, b.start, b.end, err)
				failedMu.Lock()
				failedBatches = append(failedBatches, b)
				failedMu.Unlock()
				return
			}
			fmt.Printf("[%d/%d] Complete save file: %s\n", done, totalBatches, savedPath)
		}(b)
	}

	wg.Wait()

	if len(failedBatches) > 0 {
		sort.Slice(failedBatches, func(i, j int) bool {
			return failedBatches[i].start < failedBatches[j].start
		})
		fmt.Printf("\nExport finished with %d/%d failed batch(es):\n", len(failedBatches), totalBatches)
		for _, b := range failedBatches {
			fmt.Printf("  - %06d_%06d\n", b.start, b.end)
		}
		fmt.Println("Please rerun with the same arguments to resume failed batches (completed batches will be skipped automatically).")
		return false
	}

	fmt.Printf("\nAll %d batch(es) exported successfully!\n", totalBatches)

	// 超過 1,000 筆（多批次）於全部擷取完成後自動合併為單一檔案
	if mark > defaultBatchSize {
		dirPath := filepath.Join(".", parentQid)
		mergedPath, err := mergeBatchFiles(dirPath, format.ext)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Auto-merge failed: %v\n", err)
			return false
		}
		fmt.Printf("Merged all %d batches into: %s\n", totalBatches, mergedPath)
	}

	return true
}

// validateHeadlessArgs 檢查 headless 模式（-QID / -N）的參數是否完整合法，回傳所有錯誤訊息。
func validateHeadlessArgs(qidProvided, nProvided bool, qid string, n int) []string {
	var errs []string
	if !qidProvided || strings.TrimSpace(qid) == "" {
		errs = append(errs, "missing or empty -QID argument")
	}
	if !nProvided || n <= 0 {
		errs = append(errs, "missing or invalid -N argument (must be a positive integer)")
	}
	return errs
}

func main() {
	// 支援透過環境變數 `MAX_GOROUTINES` 或命令列參數 `-MAX_ROUTINES`（別名 `-max_routines`）設定並發數
	defaultMax := 2
	if env := os.Getenv("MAX_GOROUTINES"); env != "" {
		if n, err := strconv.Atoi(env); err == nil && n > 0 {
			defaultMax = n
		}
	}
	// 標準參數為 -MAX_ROUTINES；-max_routines 為別名，皆為可選參數。
	maxG := flag.Int("MAX_ROUTINES", defaultMax, "maximum concurrent goroutines for requests")
	flag.IntVar(maxG, "max_routines", defaultMax, "alias for -MAX_ROUTINES")

	// 標準參數為 -QID、-N；-qid、-n 為相容用的別名。
	qidFlag := flag.String("QID", "", "Web of Science parent QID or full search URL (headless mode)")
	flag.StringVar(qidFlag, "qid", "", "alias for -QID")
	nFlag := flag.Int("N", 0, "Export quantity (headless mode)")
	flag.IntVar(nFlag, "n", 0, "alias for -N")

	// 標準參數為 -FORMAT；-format 為別名，皆為可選參數，預設 plain_text。
	formatFlag := flag.String("FORMAT", "plain_text", "export format: plain_text/txt, bibtex/bib, endnote/ciw, ris")
	flag.StringVar(formatFlag, "format", "plain_text", "alias for -FORMAT")

	// 獨立合併既有資料夾的選用參數
	mergeDirFlag := flag.String("MERGE_DIR", "", "merge existing exported batch files in the specified directory and exit")
	flag.StringVar(mergeDirFlag, "merge_dir", "", "alias for -MERGE_DIR")
	flag.Parse()

	if *maxG <= 0 {
		fmt.Fprintln(os.Stderr, "Error: -MAX_ROUTINES must be a positive integer")
		os.Exit(1)
	}

	formatProvided := false
	qidProvided, nProvided := false, false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "QID", "qid":
			qidProvided = true
		case "N", "n":
			nProvided = true
		case "FORMAT", "format":
			formatProvided = true
		}
	})

	format, err := resolveExportFormat(*formatFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}

	// 單獨合併既有資料夾模式
	if strings.TrimSpace(*mergeDirFlag) != "" {
		dir := strings.TrimSpace(*mergeDirFlag)
		if formatProvided {
			mergedPath, err := mergeBatchFiles(dir, format.ext)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Error:", err)
				os.Exit(1)
			}
			fmt.Println("Merge complete:", mergedPath)
			return
		}
		exts, err := detectMergeExt(dir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
		if len(exts) == 0 {
			fmt.Fprintf(os.Stderr, "Error: no mergeable batch files found in %s\n", dir)
			os.Exit(1)
		}
		for _, ext := range exts {
			mergedPath, err := mergeBatchFiles(dir, ext)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Error:", err)
				os.Exit(1)
			}
			fmt.Println("Merge complete:", mergedPath)
		}
		return
	}

	if qidProvided || nProvided {
		extractedQID := extractQID(*qidFlag)
		if errs := validateHeadlessArgs(qidProvided, nProvided, extractedQID, *nFlag); len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintln(os.Stderr, "Error:", e)
			}
			fmt.Fprintln(os.Stderr, "Usage: ./WOSResultsExportTool.exe -QID <QID_or_URL> -N <quantity>")
			os.Exit(1)
		}
		if !runExport(extractedQID, *nFlag, *maxG, format) {
			os.Exit(1)
		}
		return
	}

	scanner := bufio.NewScanner(os.Stdin)
	for {
		clearScreen()
		fmt.Println("Please enter QID (or paste the full Web of Science search URL):")
		fmt.Println("Example: www.webofscience.com/wos/woscc/summary/104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797/relevance/1")
		fmt.Println("     or: 104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797")
		if !scanner.Scan() {
			return
		}
		parentQid := extractQID(scanner.Text())
		if parentQid == "" {
			fmt.Println("QID cannot be empty. Press Enter to retry.")
			scanner.Scan()
			continue
		}

		fmt.Print("Export quantity: ")
		if !scanner.Scan() {
			return
		}
		mark, err := strconv.Atoi(strings.TrimSpace(scanner.Text()))
		if err != nil || mark <= 0 {
			fmt.Println("Export quantity must be a positive integer. Press Enter to retry.")
			scanner.Scan()
			continue
		}

		runExport(parentQid, mark, *maxG, format)

		for {
			fmt.Println("Press Enter to restart or type 'exit' to quit.")
			if !scanner.Scan() {
				return
			}
			input := strings.TrimSpace(scanner.Text())
			if strings.EqualFold(input, "exit") {
				return
			} else if input == "" {
				break
			}
		}
	}
}
