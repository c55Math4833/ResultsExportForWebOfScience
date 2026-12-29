# Results Export For WebOfScience
[English](README.md) | [繁體中文](README_zhTW.md)

使用 Go 语言撰写的 Web of Science 搜索结果导出工具，支持导出为纯文本（Plain Text）、BibTeX、EndNote 与 RIS 格式（特别适用于同时有几千篇要导出时），可使用 go build 封装至不同作业环境使用，封装后则不须另外进行 Go 语言环境建置。

## 需求

1. 可以合法使用 Web of Science 的网络环境。
2. 封装后的程序档（无须特别环境建置）或是本代码（需要 Go 语言环境）。

## 交互模式

1. 于 Web of Science 搜索页面完成搜索。
2. 运行代码 `WebOfScienceResultsExport.go` 或封装后的程序。
3. 输入 Web of Science 搜索页面之页面 QID。
	> 举例：当网址为 "www.webofscience.com/wos/woscc/summary/104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797/relevance/1" 时，QID = 104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797。

4. 输入要导出的文献总数。
5. 等候搜索结果导出完成；完成后按 Enter 可重新运行，输入 `exit` 则退出程序。
	> 注：有时由于网络问题会产生极小之空文档，重新运行即可。

	> 注：受限于 Web of Science 网页本身限制，导出大于 100,000 笔数据时，超过 100,000 之文献无法导出。

6. [可选] 合并数据（仅支持 `plain_text` / `.txt` 格式）：于搜索结果导出之文件夹可运行代码 `WebOfScienceSplice.go` 或封装后的程序（`WOSExportSpliceTool.exe`），将输出数据合并为单个文本文档。

## 纯命令行模式（headless）

除了交互式输入，也可以直接通过命令行参数带入 QID 与导出数量，一次执行完成（也支持小写别名 `-qid`、`-n`）：

```powershell
./WOSResultsExportTool.exe -QID <QID> -N <导出数量>
```

例如：

```powershell
./WOSResultsExportTool.exe -QID 104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797 -N 500
```

## 其他可选参数

以下参数均为可选，交互模式与纯命令行模式都可以搭配使用：

| 参数 | 说明 | 默认值 |
| --- | --- | --- |
| `-MAX_ROUTINES <数量>`（别名 `-max_routines`） | 设置同时进行的导出请求数量（整数）；也可通过环境变量 `MAX_GOROUTINES` 设置默认值 | 2 |
| `-FORMAT <格式>`（别名 `-format`） | 设置导出格式（字符串，不分大小写）。可选：`plain_text`（别名 `txt`）、`bibtex`（别名 `bib`）、`endnote`（别名 `ciw`）、`ris` | `plain_text` |
