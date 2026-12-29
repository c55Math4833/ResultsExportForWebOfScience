package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"flag"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// exportFormat 描述一種匯出格式對應的 WoS API 端點與參數。
type exportFormat struct {
	url     string
	action  string
	fileOpt string
	ext     string
}

var exportFormats = map[string]exportFormat{
	"plain_text": {url: "https://www.webofscience.com/api/wosnx/indic/export/saveToFile", action: "saveToFieldTagged", fileOpt: "othersoftware", ext: "txt"},
	"bibtex":     {url: "https://www.webofscience.com/api/wosnx/indic/export/saveToFile", action: "saveToBibtex", fileOpt: "othersoftware", ext: "bib"},
	"endnote":    {url: "https://www.webofscience.com/api/wosnx/indic/endnote/saveToEndnote", action: "saveToRef", fileOpt: "othersoftware", ext: "ciw"},
	"ris":        {url: "https://www.webofscience.com/api/wosnx/indic/export/saveToFile", action: "saveToRIS", fileOpt: "othersoftware", ext: "ris"},
}

var formatAliases = map[string]string{
	"plain_text": "plain_text", "txt": "plain_text",
	"bibtex": "bibtex", "bib": "bibtex",
	"endnote": "endnote", "ciw": "endnote",
	"ris": "ris",
}

// resolveExportFormat 把使用者輸入的 -FORMAT 值（含別名、不分大小寫）轉成對應的 exportFormat。
func resolveExportFormat(raw string) (exportFormat, error) {
	canonical, ok := formatAliases[strings.ToLower(raw)]
	if !ok {
		return exportFormat{}, fmt.Errorf("不合法的 -FORMAT 參數：%s（可用選項：plain_text/txt, bibtex/bib, endnote/ciw, ris）", raw)
	}
	return exportFormats[canonical], nil
}

func SendRequestWOS(parentQid string, start int, end int, sid string, format exportFormat) (string, bool) {
	url := format.url
	payload := map[string]interface{}{
		"parentQid":            parentQid,
		"sortBy":               "relevance",
		"displayTimesCited":    "true",
		"displayCitedRefs":     "true",
		"product":              "UA",
		"colName":              "WOS",
		"displayUsageInfo":     "true",
		"fileOpt":              format.fileOpt,
		"action":               format.action,
		"markFrom":             strconv.Itoa(start),
		"markTo":               strconv.Itoa(end),
		"view":                 "summary",
		"isRefQuery":           "false",
		"locale":               "en_US",
		"fieldList":            []string{"AUTHORS", "TITLE", "SOURCE", "CONFERENCE_INFO", "CITTIMES", "ACCESSION_NUM", "AUTHORSIDENTIFIERS", "ISSN", "PMID", "ABSTRACT", "ADDRS", "AFFILIATIONS", "DOCTYPE", "KEYWORDS", "JCR_CATEGORY", "SUBJECT_CATEGORY", "WOS_EDITIONS", "CITREF", "CITREFC", "USAGEIND", "HOT_PAPER", "HIGHLY_CITED", "FUNDING", "PUBINFO", "OPEN_ACCESS", "PAGEC", "SABBR", "IDS", "LANG"},
	}
	jsonPayload, _ := json.Marshal(payload)

	req, _ := http.NewRequest("POST", url, bytes.NewBuffer(jsonPayload))
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:145.0) Gecko/20100101 Firefox/145.0")
	req.Header.Set("Accept", "application/json, text/plain, */*")
//	req.Header.Set("Accept-Language", "zh-TW,en-US;q=0.7,en;q=0.3")
//	req.Header.Set("Accept-Encoding", "")
	req.Header.Set("X-1P-WOS-SID", sid)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://www.webofscience.com")
	req.Header.Set("DNT", "1")
	req.Header.Set("Connection", "keep-alive")
	req.Header.Set("Referer", "https://www.webofscience.com/wos/woscc/summary/" + parentQid + "/relevance/1(overlay:export/exp)")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-GPC", "1")
	req.Header.Set("TE", "trailers")

	client := &http.Client{
		Timeout: 60 * time.Second,
	}

	resp, err := client.Do(req)
	if err != nil {
		fmt.Println("Request error:", err)
		return "", false
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusGatewayTimeout {
		fmt.Println("Received 504 Timeout, retrying...")
		time.Sleep(2 * time.Second)
		return SendRequestWOS(parentQid, start, end, sid, format)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		fmt.Println("Error reading response:", err)
		return "", false
	}

	if resp.StatusCode != http.StatusOK {
		fmt.Printf("WoS 回應錯誤，狀態碼：%d\n", resp.StatusCode)
		return "", false
	}

	var errBody map[string]interface{}
	if json.Unmarshal(body, &errBody) == nil {
		msg := string(body)
		if m, ok := errBody["message"].(string); ok && m != "" {
			msg = m
		} else if m, ok := errBody["error"].(string); ok && m != "" {
			msg = m
		}
		fmt.Println("QID 錯誤，WoS 回應：", msg)
		return "", false
	}

	return string(body), true
}

func SaveDataAsFile(data string, start int, end int, parentQid string, ext string) {
	if data != "" {
		dirPath := "./" + parentQid
		if _, err := os.Stat(dirPath); os.IsNotExist(err) {
			err := os.MkdirAll(dirPath, os.ModePerm)
			if err != nil {
				fmt.Println("Error creating directory: ", err)
				return
			}
		}
		filePath := fmt.Sprintf("%s/%06d_%06d.%s", dirPath, start, end, ext)
		err := os.WriteFile(filePath, []byte(data), 0644)
		if err != nil {
			fmt.Println("Error saving file: ", err)
		} else {
			fmt.Println("Complete save file: ", filePath)
		}
	} else {
		fmt.Println("Can't find data.")
	}
}

func clearScreen() {
	switch runtime.GOOS {
	case "windows":
		cmd := exec.Command("cmd", "/c", "cls")
		cmd.Stdout = os.Stdout
		cmd.Run()
	case "linux", "darwin": // Linux and macOS
		cmd := exec.Command("clear")
		cmd.Stdout = os.Stdout
		cmd.Run()
	}
}

func fileExists(filePath string) bool {
	_, err := os.Stat(filePath)
	return err == nil
}

func fileSize(filePath string) int64 {
	fileInfo, err := os.Stat(filePath)
	if err != nil {
		return 0
	}
	return fileInfo.Size() / 1024
}

func GetSID() string {
	resp, err := http.Get("http://www.webofknowledge.com/")
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()

	redirectedURL := resp.Request.URL.String()

	parsedURL, err := url.Parse(redirectedURL)
	if err != nil {
		panic(err)
	}
	queryParams := parsedURL.Query()

	referrer := queryParams.Get("referrer")
	re := regexp.MustCompile("SID=([^&]+)")
	match := re.FindStringSubmatch(referrer)

	if len(match) > 1 {
		sid := match[1]
		fmt.Println("SID from referrer:", sid)
		return sid
	} else {
		sid, exists := queryParams["SID"]
		if exists {
			fmt.Println("SID from query params:", sid[0])
			return sid[0]
		} else {
			fmt.Println("SID not found")
			return ""
		}
	}
}

// runExport 執行一次完整的匯出工作（依需要分批、並發下載），回傳是否至少有一批成功。
func runExport(parentQid string, mark int, maxGoroutines int, format exportFormat) bool {
	sid := GetSID()

	var wg sync.WaitGroup
	var successCount int32
	guard := make(chan struct{}, maxGoroutines)

	if mark < 1000 {
		wg.Add(1)
		guard <- struct{}{}
		go func() {
			defer wg.Done()
			data, ok := SendRequestWOS(parentQid, 1, mark, sid, format)
			if ok {
				SaveDataAsFile(data, 1, mark, parentQid, format.ext)
				atomic.AddInt32(&successCount, 1)
			}
			<-guard
		}()
	} else {
		start := 1
		for start <= mark {
			end := start + 999
			if end > mark {
				end = mark
			}
			wg.Add(1)
			guard <- struct{}{}
			go func(s, e int) {
				defer wg.Done()
				filePath := fmt.Sprintf("%s/%06d_%06d.%s", parentQid, s, e, format.ext)
				if fileExists(filePath) && fileSize(filePath) > 2000 {
					fmt.Println("Skipping file:", filePath)
					atomic.AddInt32(&successCount, 1)
					<-guard
					return
				}
				data, ok := SendRequestWOS(parentQid, s, e, sid, format)
				if ok {
					SaveDataAsFile(data, s, e, parentQid, format.ext)
					atomic.AddInt32(&successCount, 1)
				}
				<-guard
			}(start, end)
			start = end + 1
		}
	}

	wg.Wait()
	return successCount > 0
}

// validateHeadlessArgs 檢查 headless 模式（-QID / -n）的參數是否完整合法，回傳所有錯誤訊息。
func validateHeadlessArgs(qidProvided, nProvided bool, qid string, n int) []string {
	var errs []string
	if !qidProvided || qid == "" {
		errs = append(errs, "缺少或空白的 -QID 參數")
	}
	if !nProvided || n <= 0 {
		errs = append(errs, "缺少或不合法的 -N 參數（必須為正整數）")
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
	qidFlag := flag.String("QID", "", "Web of Science parent QID (headless mode)")
	flag.StringVar(qidFlag, "qid", "", "alias for -QID")
	nFlag := flag.Int("N", 0, "Export quantity (headless mode)")
	flag.IntVar(nFlag, "n", 0, "alias for -N")

	// 標準參數為 -FORMAT；-format 為別名，皆為可選參數，預設 plain_text。
	formatFlag := flag.String("FORMAT", "plain_text", "export format: plain_text/txt, bibtex/bib, endnote/ciw, ris")
	flag.StringVar(formatFlag, "format", "plain_text", "alias for -FORMAT")
	flag.Parse()

	format, err := resolveExportFormat(*formatFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "錯誤：", err)
		os.Exit(1)
	}

	// 判斷使用者是否「有帶」-QID/-qid 或 -N/-n（區分沒給 vs 給了預設值）
	qidProvided, nProvided := false, false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "QID", "qid":
			qidProvided = true
		case "N", "n":
			nProvided = true
		}
	})

	if qidProvided || nProvided {
		if errs := validateHeadlessArgs(qidProvided, nProvided, *qidFlag, *nFlag); len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintln(os.Stderr, "錯誤：", e)
			}
			fmt.Fprintln(os.Stderr, "用法： ./WOSResultsExportTool.exe -QID <QID> -N <數量>")
			os.Exit(1)
		}
		if !runExport(*qidFlag, *nFlag, *maxG, format) {
			os.Exit(1)
		}
		return
	}

	scanner := bufio.NewScanner(os.Stdin)
	for {
		clearScreen()
		var parentQid string
		fmt.Print("Please enter QID:\n")
		fmt.Print("Example: If URL = 'www.webofscience.com/wos/woscc/summary/104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797/relevance/1'\n")
		fmt.Print("Then, QID = '104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797'\n")
		fmt.Scanln(&parentQid)

		var mark int
		fmt.Print("Export quantity: ")
		fmt.Scanln(&mark)

		runExport(parentQid, mark, *maxG, format)

		for {
			fmt.Println("Press Enter to restart or type 'exit' to quit.")
			scanner.Scan()
			input := scanner.Text()
			if input == "exit" {
				return
			} else if input == "" {
				break
			}
		}
	}
}
