package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// ServeHostedImage serves cached upstream images via our system's external URL.
func ServeHostedImage(c *gin.Context) {
	filename := c.Param("filename")
	filePath, mimeType, ok := service.ResolveHostedImageFile(filename)
	if !ok {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "public, max-age=86400")
	c.Header("Content-Type", mimeType)
	c.File(filePath)
}
