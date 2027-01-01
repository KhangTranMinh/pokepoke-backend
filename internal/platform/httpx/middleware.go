package httpx

// Các middleware chung. Hình dạng luôn là: nhận handler `next`, trả handler mới bọc ngoài.
// Code TRƯỚC next.ServeHTTP chạy lúc request đi vào, code SAU nó chạy lúc response đi ra
// (giống trước / sau chain.proceed(request) trong OkHttp Interceptor).

import (
	"net/http"
)

// Chain applies middleware so that the first one is the outermost.
func Chain(h http.Handler, mw ...func(http.Handler) http.Handler) http.Handler {
	// Bọc từ trong ra ngoài, nên phần tử đầu danh sách là lớp ngoài cùng.
	for i := len(mw) - 1; i >= 0; i-- {
		h = mw[i](h)
	}
	return h
}
