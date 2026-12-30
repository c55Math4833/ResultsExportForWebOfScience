//go:build windows

package main

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	modWinHTTP                = syscall.NewLazyDLL("winhttp.dll")
	procWinHttpOpen           = modWinHTTP.NewProc("WinHttpOpen")
	procWinHttpConnect        = modWinHTTP.NewProc("WinHttpConnect")
	procWinHttpOpenRequest    = modWinHTTP.NewProc("WinHttpOpenRequest")
	procWinHttpAddReqHeaders  = modWinHTTP.NewProc("WinHttpAddRequestHeaders")
	procWinHttpSendRequest    = modWinHTTP.NewProc("WinHttpSendRequest")
	procWinHttpReceiveResp    = modWinHTTP.NewProc("WinHttpReceiveResponse")
	procWinHttpQueryHeaders   = modWinHTTP.NewProc("WinHttpQueryHeaders")
	procWinHttpQueryDataAvail = modWinHTTP.NewProc("WinHttpQueryDataAvailable")
	procWinHttpReadData       = modWinHTTP.NewProc("WinHttpReadData")
	procWinHttpCloseHandle    = modWinHTTP.NewProc("WinHttpCloseHandle")
	procWinHttpSetTimeouts    = modWinHTTP.NewProc("WinHttpSetTimeouts")
	procWinHttpSetOption      = modWinHTTP.NewProc("WinHttpSetOption")
	procWinHttpQueryOption    = modWinHTTP.NewProc("WinHttpQueryOption")
)

const (
	winhttpAccessTypeDefaultProxy   = 0
	winhttpAccessTypeAutomaticProxy = 4
	winhttpFlagSecure               = 0x00800000
	winhttpAddReqFlagAdd            = 0x20000000
	winhttpAddReqFlagReplace        = 0x80000000
	winhttpQueryStatusCode          = 19
	winhttpQueryFlagNumber          = 0x20000000
	winhttpOptionURL                = 34
	winhttpOptionRedirectPolicy     = 88
	winhttpRedirectPolicyAlways     = 2
	winhttpHeaderNameByIndex        = 0
	winhttpNoHeaderIndex            = 0
)

func winHttpCloseHandle(h uintptr) {
	if h != 0 {
		procWinHttpCloseHandle.Call(h)
	}
}

func openWinHTTPSession(userAgent string, timeout time.Duration) (uintptr, error) {
	uaPtr, err := syscall.UTF16PtrFromString(userAgent)
	if err != nil {
		return 0, err
	}
	hSession, _, callErr := procWinHttpOpen.Call(
		uintptr(unsafe.Pointer(uaPtr)),
		winhttpAccessTypeAutomaticProxy,
		0, 0, 0,
	)
	if hSession == 0 {
		hSession, _, callErr = procWinHttpOpen.Call(
			uintptr(unsafe.Pointer(uaPtr)),
			winhttpAccessTypeDefaultProxy,
			0, 0, 0,
		)
	}
	if hSession == 0 {
		return 0, fmt.Errorf("WinHttpOpen failed: %w", callErr)
	}

	ms := int(timeout.Milliseconds())
	if ms <= 0 {
		ms = 30000
	}
	procWinHttpSetTimeouts.Call(hSession, uintptr(ms), uintptr(ms), uintptr(ms), uintptr(ms))
	return hSession, nil
}

func parseHostPort(u *url.URL) (string, uint16, bool, error) {
	isHTTPS := strings.EqualFold(u.Scheme, "https")
	host := u.Hostname()
	if host == "" {
		return "", 0, false, fmt.Errorf("invalid URL host: %s", u.String())
	}
	port := uint16(80)
	if isHTTPS {
		port = 443
	}
	if pStr := u.Port(); pStr != "" {
		p, err := strconv.Atoi(pStr)
		if err != nil || p <= 0 || p > 65535 {
			return "", 0, false, fmt.Errorf("invalid port in URL: %s", pStr)
		}
		port = uint16(p)
	}
	return host, port, isHTTPS, nil
}

func httpPostJSON(targetURL string, headers map[string]string, body []byte, timeout time.Duration) (int, []byte, error) {
	u, err := url.Parse(targetURL)
	if err != nil {
		return 0, nil, err
	}
	host, port, isHTTPS, err := parseHostPort(u)
	if err != nil {
		return 0, nil, err
	}

	ua := headers["User-Agent"]
	if ua == "" {
		ua = "Mozilla/5.0"
	}
	hSession, err := openWinHTTPSession(ua, timeout)
	if err != nil {
		return 0, nil, err
	}
	defer winHttpCloseHandle(hSession)

	hostPtr, err := syscall.UTF16PtrFromString(host)
	if err != nil {
		return 0, nil, err
	}
	hConnect, _, callErr := procWinHttpConnect.Call(hSession, uintptr(unsafe.Pointer(hostPtr)), uintptr(port), 0)
	if hConnect == 0 {
		return 0, nil, fmt.Errorf("WinHttpConnect failed: %w", callErr)
	}
	defer winHttpCloseHandle(hConnect)

	methodPtr, _ := syscall.UTF16PtrFromString("POST")
	reqPath := u.RequestURI()
	pathPtr, err := syscall.UTF16PtrFromString(reqPath)
	if err != nil {
		return 0, nil, err
	}
	var flags uintptr
	if isHTTPS {
		flags = winhttpFlagSecure
	}
	hRequest, _, callErr := procWinHttpOpenRequest.Call(
		hConnect,
		uintptr(unsafe.Pointer(methodPtr)),
		uintptr(unsafe.Pointer(pathPtr)),
		0, 0, 0,
		flags,
	)
	if hRequest == 0 {
		return 0, nil, fmt.Errorf("WinHttpOpenRequest failed: %w", callErr)
	}
	defer winHttpCloseHandle(hRequest)

	// 加入所有請求標頭（User-Agent 已於 WinHttpOpen 設定）
	var hdrBuilder strings.Builder
	for k, v := range headers {
		if strings.EqualFold(k, "User-Agent") {
			continue
		}
		hdrBuilder.WriteString(k)
		hdrBuilder.WriteString(": ")
		hdrBuilder.WriteString(v)
		hdrBuilder.WriteString("\r\n")
	}
	if hdrBuilder.Len() > 0 {
		hdrU16, err := syscall.UTF16FromString(hdrBuilder.String())
		if err != nil {
			return 0, nil, err
		}
		r, _, callErr := procWinHttpAddReqHeaders.Call(
			hRequest,
			uintptr(unsafe.Pointer(&hdrU16[0])),
			uintptr(len(hdrU16)-1),
			winhttpAddReqFlagAdd|winhttpAddReqFlagReplace,
		)
		if r == 0 {
			return 0, nil, fmt.Errorf("WinHttpAddRequestHeaders failed: %w", callErr)
		}
	}

	var bodyPtr uintptr
	bodyLen := uintptr(len(body))
	if len(body) > 0 {
		bodyPtr = uintptr(unsafe.Pointer(&body[0]))
	}
	r, _, callErr := procWinHttpSendRequest.Call(
		hRequest,
		0, 0,
		bodyPtr, bodyLen, bodyLen,
		0,
	)
	if r == 0 {
		return 0, nil, fmt.Errorf("WinHttpSendRequest failed: %w", callErr)
	}

	r, _, callErr = procWinHttpReceiveResp.Call(hRequest, 0)
	if r == 0 {
		return 0, nil, fmt.Errorf("WinHttpReceiveResponse failed: %w", callErr)
	}

	var statusCode uint32
	statusSize := uint32(unsafe.Sizeof(statusCode))
	r, _, callErr = procWinHttpQueryHeaders.Call(
		hRequest,
		winhttpQueryStatusCode|winhttpQueryFlagNumber,
		winhttpHeaderNameByIndex,
		uintptr(unsafe.Pointer(&statusCode)),
		uintptr(unsafe.Pointer(&statusSize)),
		winhttpNoHeaderIndex,
	)
	if r == 0 {
		return 0, nil, fmt.Errorf("WinHttpQueryHeaders failed: %w", callErr)
	}

	var respBuf []byte
	for {
		var avail uint32
		r, _, callErr = procWinHttpQueryDataAvail.Call(hRequest, uintptr(unsafe.Pointer(&avail)))
		if r == 0 {
			return int(statusCode), nil, fmt.Errorf("WinHttpQueryDataAvailable failed: %w", callErr)
		}
		if avail == 0 {
			break
		}
		chunk := make([]byte, avail)
		var read uint32
		r, _, callErr = procWinHttpReadData.Call(
			hRequest,
			uintptr(unsafe.Pointer(&chunk[0])),
			uintptr(avail),
			uintptr(unsafe.Pointer(&read)),
		)
		if r == 0 {
			return int(statusCode), nil, fmt.Errorf("WinHttpReadData failed: %w", callErr)
		}
		if read == 0 {
			break
		}
		respBuf = append(respBuf, chunk[:read]...)
	}

	return int(statusCode), respBuf, nil
}

func httpGetRedirectURL(targetURL string, timeout time.Duration) (string, error) {
	u, err := url.Parse(targetURL)
	if err != nil {
		return "", err
	}
	host, port, isHTTPS, err := parseHostPort(u)
	if err != nil {
		return "", err
	}

	hSession, err := openWinHTTPSession("Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:145.0) Gecko/20100101 Firefox/145.0", timeout)
	if err != nil {
		return "", err
	}
	defer winHttpCloseHandle(hSession)

	hostPtr, err := syscall.UTF16PtrFromString(host)
	if err != nil {
		return "", err
	}
	hConnect, _, callErr := procWinHttpConnect.Call(hSession, uintptr(unsafe.Pointer(hostPtr)), uintptr(port), 0)
	if hConnect == 0 {
		return "", fmt.Errorf("WinHttpConnect failed: %w", callErr)
	}
	defer winHttpCloseHandle(hConnect)

	methodPtr, _ := syscall.UTF16PtrFromString("GET")
	pathPtr, err := syscall.UTF16PtrFromString(u.RequestURI())
	if err != nil {
		return "", err
	}
	var flags uintptr
	if isHTTPS {
		flags = winhttpFlagSecure
	}
	hRequest, _, callErr := procWinHttpOpenRequest.Call(
		hConnect,
		uintptr(unsafe.Pointer(methodPtr)),
		uintptr(unsafe.Pointer(pathPtr)),
		0, 0, 0,
		flags,
	)
	if hRequest == 0 {
		return "", fmt.Errorf("WinHttpOpenRequest failed: %w", callErr)
	}
	defer winHttpCloseHandle(hRequest)

	policy := uint32(winhttpRedirectPolicyAlways)
	procWinHttpSetOption.Call(
		hRequest,
		winhttpOptionRedirectPolicy,
		uintptr(unsafe.Pointer(&policy)),
		uintptr(unsafe.Sizeof(policy)),
	)

	r, _, callErr := procWinHttpSendRequest.Call(hRequest, 0, 0, 0, 0, 0, 0)
	if r == 0 {
		return "", fmt.Errorf("WinHttpSendRequest failed: %w", callErr)
	}
	r, _, callErr = procWinHttpReceiveResp.Call(hRequest, 0)
	if r == 0 {
		return "", fmt.Errorf("WinHttpReceiveResponse failed: %w", callErr)
	}

	var bufLen uint32
	procWinHttpQueryOption.Call(hRequest, winhttpOptionURL, 0, uintptr(unsafe.Pointer(&bufLen)))
	if bufLen == 0 {
		return targetURL, nil
	}
	u16Buf := make([]uint16, bufLen/2+1)
	r, _, callErr = procWinHttpQueryOption.Call(
		hRequest,
		winhttpOptionURL,
		uintptr(unsafe.Pointer(&u16Buf[0])),
		uintptr(unsafe.Pointer(&bufLen)),
	)
	if r == 0 {
		return "", fmt.Errorf("WinHttpQueryOption(URL) failed: %w", callErr)
	}
	return syscall.UTF16ToString(u16Buf), nil
}
