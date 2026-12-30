# Results Export For WebOfScience
[English](README.md) | [简体中文](README_zhCN.md)

使用 Go 語言撰寫的單一執行檔 Web of Science 搜尋結果匯出工具，支援匯出為純文字（Plain Text）、BibTeX、EndNote 與 RIS 格式（特別適用於同時有幾千篇要匯出時）。當匯出數量超過 1,000 筆時，擷取完成後會自動將所有分批檔案合併為單一檔案；可使用 `go build` 封裝至不同作業環境使用，封裝後無須另外建置 Go 環境。

## 需求

1. 可以合法使用 Web of Science 的網路環境。
2. 封裝後的程式檔（`WOSResultsExportTool.exe`，無須特別環境建置）或是本代碼（需要 Go 語言環境）。

## 互動模式

1. 於 Web of Science 搜尋頁面完成搜尋。
2. 執行代碼 `WebOfScienceResultsExport.go` 或封裝後的 `WOSResultsExportTool.exe`。
3. 輸入 Web of Science 搜尋頁面之頁面 QID，**或直接貼上完整搜尋結果網址**（程式會自動擷取 QID）。
	> 舉例：當網址為 `"www.webofscience.com/wos/woscc/summary/104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797/relevance/1"` 時，QID = `104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797`。

4. 輸入要匯出的文獻總數。
5. 等候搜尋結果匯出完成：
	- 若匯出超過 1,000 筆且全部批次皆成功，程式會**自動合併**所有分批檔案為單一檔案（`T_000001_<總數>.<副檔名>`），所有格式皆支援。
	- 完成後按 Enter 可重新執行，輸入 `exit` 則結束程式。
	> 註：遇到暫時性網路或伺服器逾時會自動重試；若仍有部分批次失敗，重新執行相同參數即可自動續傳（已完成的批次會自動跳過）。

	> 註：受限於 Web of Science 網頁本身限制，匯出大於 100,000 筆資料時，超過 100,000 之文獻無法匯出。

## 純命令列模式（headless）

除了互動式輸入，也可以直接透過命令列參數帶入 QID（或完整 WoS 網址）與匯出數量，一次執行完成（亦支援小寫別名 `-qid`、`-n`）：

```powershell
./WOSResultsExportTool.exe -QID <QID或網址> -N <匯出數量>
```

例如：

```powershell
./WOSResultsExportTool.exe -QID 104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797 -N 2500
```

## 其他可選參數

以下參數皆為可選，互動模式與純命令列模式都可以搭配使用：

| 參數 | 說明 | 預設值 |
| --- | --- | --- |
| `-MAX_ROUTINES <數量>`（別名 `-max_routines`） | 設定同時進行的匯出請求數量（整數）；亦可透過環境變數 `MAX_GOROUTINES` 設定預設值 | 2 |
| `-FORMAT <格式>`（別名 `-format`） | 設定匯出格式（字串，不分大小寫）。可選：`plain_text`（別名 `txt`）、`bibtex`（別名 `bib`）、`endnote`（別名 `ciw`）、`ris` | `plain_text` |
| `-MERGE_DIR <資料夾路徑>`（別名 `-merge_dir`） | 獨立合併模式：直接合併指定資料夾內既有的分批匯出檔案後結束（可搭配 `-FORMAT` 指定單一格式） | *(無)* |
