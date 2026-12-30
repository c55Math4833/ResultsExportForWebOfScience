# Results Export For WebOfScience
[繁體中文](README_zhTW.md) | [简体中文](README_zhCN.md)

A single-executable Go tool for exporting Web of Science search results (plain text, BibTeX, EndNote, or RIS; especially useful when several thousand articles are to be exported at once). When exporting more than 1,000 records, it automatically merges all downloaded batches into a single file upon completion. It can be packaged for different operating environments using Go Build, requiring no Go runtime after packaging.

## Requirements

1. Legal network access to Web of Science.
2. Packaged executable (`WOSResultsExportTool.exe`, no extra setup required) or this source code (requires Go).

## Interactive mode

1. Complete the search on the Web of Science search page.
2. Run `WebOfScienceResultsExport.go` or `WOSResultsExportTool.exe`.
3. Enter the QID **or directly paste the full Web of Science search result URL** (the QID will be extracted automatically).
    > For example: When the URL is `"www.webofscience.com/wos/woscc/summary/104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797/relevance/1"`, QID = `104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797`.

4. Enter the total number of documents to be exported.
5. Wait for the export to finish.
    - If more than 1,000 documents are exported and all batches succeed, all batch files are **automatically merged** into a single file (`T_000001_<total>.<ext>`) inside the output folder (supported for all formats).
    - After completion, press Enter to start another export, or type `exit` to quit.
    > Note: Transient network/server errors are automatically retried. If any batches still fail, rerun with the same QID/quantity—completed batches are skipped automatically.

    > Note: Due to the limitations of the Web of Science web page itself, when exporting more than 100,000 documents, documents exceeding 100,000 cannot be exported.

## Headless mode (command-line arguments)

Instead of the interactive prompts, you can run the export directly by passing the QID (or full WoS URL) and the export quantity as command-line arguments (lowercase aliases `-qid` and `-n` are also supported):

```powershell
./WOSResultsExportTool.exe -QID <QID_or_URL> -N <quantity>
```

For example:

```powershell
./WOSResultsExportTool.exe -QID 104f891b-a88b-4f4a-bb8d-da4112e85882-c5b07797 -N 2500
```

## Other optional parameters

These parameters are optional and can be combined with either interactive or headless mode:

| Parameter | Description | Default |
| --- | --- | --- |
| `-MAX_ROUTINES <number>` (alias `-max_routines`) | Maximum number of concurrent export requests (integer). Can also be set via the `MAX_GOROUTINES` environment variable | 2 |
| `-FORMAT <format>` (alias `-format`) | Export format (string). One of: `plain_text` (alias `txt`), `bibtex` (alias `bib`), `endnote` (alias `ciw`), `ris`. Case-insensitive | `plain_text` |
| `-MERGE_DIR <path>` (alias `-merge_dir`) | Standalone merge mode: merge existing exported batch files in the specified folder and exit (can be combined with `-FORMAT` to target a specific format) | *(none)* |
