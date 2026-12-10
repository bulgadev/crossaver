//go:build tools

package mobile

// Keep golang.org/x/mobile/bind in go.mod so `gomobile bind ./mobile` works
// offline and reproducibly without modifying go.mod during builds.
import _ "golang.org/x/mobile/bind"
