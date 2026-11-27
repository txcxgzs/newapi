package middleware

import "github.com/gin-gonic/gin"

// ClientHintsMiddleware requests high-entropy Client Hints headers from modern
// browsers so security & invite anti-abuse telemetry receives full OS/device info.
func ClientHintsMiddleware() gin.HandlerFunc {
	const hints = "Sec-CH-UA, Sec-CH-UA-Mobile, Sec-CH-UA-Platform, Sec-CH-UA-Platform-Version, Sec-CH-UA-Arch, Sec-CH-UA-Model, Sec-CH-UA-Bitness, Sec-CH-UA-Full-Version-List"
	return func(c *gin.Context) {
		c.Header("Accept-CH", hints)
		c.Next()
	}
}
