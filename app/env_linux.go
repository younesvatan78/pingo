package main

import "os"

// WebKitGTK's DMA-BUF renderer draws nothing on machines without working GPU acceleration
// (virtual machines, some NVIDIA drivers): the window opens blank or not at all. Pingo's
// small window does not need it. Set before GTK and WebKit start; a value the user set wins.
func init() {
	if _, ok := os.LookupEnv("WEBKIT_DISABLE_DMABUF_RENDERER"); !ok {
		os.Setenv("WEBKIT_DISABLE_DMABUF_RENDERER", "1")
	}
}
