package examples

import (
	"crypto/subtle"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/go-chi/chi/v5"
	"github.com/gorilla/mux"
	"github.com/labstack/echo/v5"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
)

// Mount is where every example serves the gateway, so the provider block
// uses endpoint = "https://<host>/terraform".
const Mount = "/terraform"

func validKey(got, want string) bool {
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// unauthenticated writes a protocol error, so Terraform users see a clear
// message instead of a bare status.
func unauthenticated(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"diagnostics":[{"severity":"error","code":"unauthenticated","summary":"Missing or invalid API key","detail":"Set X-Api-Key in the provider block headers."}]}`))
}

// NetHTTP mounts g with the standard library's ServeMux.
func NetHTTP(g *gateway.Gateway, apiKey string) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(Mount+"/", http.StripPrefix(Mount, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !validKey(r.Header.Get("X-Api-Key"), apiKey) {
			unauthenticated(w)
			return
		}
		g.ServeHTTP(w, r)
	})))
	return mux
}

// Chi mounts g in a chi router with chi-style middleware.
func Chi(g *gateway.Gateway, apiKey string) http.Handler {
	r := chi.NewRouter()
	r.Route(Mount, func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if !validKey(req.Header.Get("X-Api-Key"), apiKey) {
					unauthenticated(w)
					return
				}
				next.ServeHTTP(w, req)
			})
		})
		r.Mount("/", http.StripPrefix(Mount, g))
	})
	return r
}

// Gin mounts g in a gin engine.
func Gin(g *gateway.Gateway, apiKey string) http.Handler {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	grp := r.Group(Mount, func(c *gin.Context) {
		if !validKey(c.GetHeader("X-Api-Key"), apiKey) {
			unauthenticated(c.Writer)
			c.Abort()
			return
		}
		c.Next()
	})
	grp.Any("/*path", gin.WrapH(http.StripPrefix(Mount, g)))
	return r
}

// Echo mounts g in an Echo v5 server.
func Echo(g *gateway.Gateway, apiKey string) http.Handler {
	e := echo.New()
	grp := e.Group(Mount, func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if !validKey(c.Request().Header.Get("X-Api-Key"), apiKey) {
				unauthenticated(c.Response())
				return nil
			}
			return next(c)
		}
	})
	grp.Any("/*", echo.WrapHandler(http.StripPrefix(Mount, g)))
	return e
}

// Gorilla mounts g in a gorilla/mux router.
func Gorilla(g *gateway.Gateway, apiKey string) http.Handler {
	r := mux.NewRouter()
	sub := r.PathPrefix(Mount).Subrouter()
	sub.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if !validKey(req.Header.Get("X-Api-Key"), apiKey) {
				unauthenticated(w)
				return
			}
			next.ServeHTTP(w, req)
		})
	})
	sub.PathPrefix("/").Handler(http.StripPrefix(Mount, g))
	return r
}
