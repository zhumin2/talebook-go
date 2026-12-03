package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type ctxKey string

const userCtxKey ctxKey = "community_user_id"

type Identity struct {
	UserID   string
	Username string
	Roles    []string
}

type jwtClaims struct {
	Sub   string   `json:"sub"`
	Name  string   `json:"name"`
	Roles []string `json:"roles"`
	Exp   int64    `json:"exp"`
	Iat   int64    `json:"iat"`
}

type AuthConfig struct {
	JWTSecret  []byte
	APIKey     string
	CORSOrigin string
}

func loadAuthConfig() AuthConfig {
	secret := os.Getenv("TALEBOOK_JWT_SECRET")
	if secret == "" {
		secret = "dev-only-change-me"
	}
	origins := os.Getenv("TALEBOOK_CORS_ORIGINS")
	if origins == "" {
		origins = "*"
	}
	return AuthConfig{
		JWTSecret:  []byte(secret),
		APIKey:     os.Getenv("TALEBOOK_API_KEY"),
		CORSOrigin: origins,
	}
}

func stableID(b *Book) string {
	if b.StableID != "" {
		return b.StableID
	}
	sum := sha256.Sum256([]byte(b.Path))
	return hex.EncodeToString(sum[:])[:16]
}

func b64urlDecode(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}

func verifyJWT(token string, secret []byte) (*Identity, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("jwt: malformed")
	}
	signing := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(signing))
	want := mac.Sum(nil)
	got, err := b64urlDecode(parts[2])
	if err != nil || !hmac.Equal(got, want) {
		return nil, fmt.Errorf("jwt: bad signature")
	}
	payload, err := b64urlDecode(parts[1])
	if err != nil {
		return nil, fmt.Errorf("jwt: bad payload")
	}
	var c jwtClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, fmt.Errorf("jwt: bad claims")
	}
	if c.Sub == "" {
		return nil, fmt.Errorf("jwt: missing sub")
	}
	if c.Exp > 0 && time.Now().Unix() > c.Exp {
		return nil, fmt.Errorf("jwt: expired")
	}
	return &Identity{UserID: c.Sub, Username: c.Name, Roles: c.Roles}, nil
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (a AuthConfig) cors(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			allowed := a.CORSOrigin == "*"
			if !allowed {
				for _, o := range strings.Split(a.CORSOrigin, ",") {
					if strings.TrimSpace(o) == origin {
						allowed = true
						break
					}
				}
			}
			if allowed {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-API-Key")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	}
}

func (a AuthConfig) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := bearerToken(r)
		if tok == "" {
			tok = r.URL.Query().Get("token")
		}
		if tok == "" {
			apiErr(w, http.StatusUnauthorized, "auth.required", "需要社区登录凭据")
			return
		}
		id, err := verifyJWT(tok, a.JWTSecret)
		if err != nil {
			apiErr(w, http.StatusUnauthorized, "auth.invalid", err.Error())
			return
		}
		ctx := context.WithValue(r.Context(), userCtxKey, id)
		next(w, r.WithContext(ctx))
	}
}

func (a AuthConfig) requireService(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.APIKey == "" {
			apiErr(w, http.StatusForbidden, "service.disabled", "服务端接口未启用")
			return
		}
		key := r.Header.Get("X-API-Key")
		if key == "" || !hmac.Equal([]byte(key), []byte(a.APIKey)) {
			apiErr(w, http.StatusForbidden, "service.invalid", "API Key 无效")
			return
		}
		next(w, r)
	}
}

func currentUser(r *http.Request) *Identity {
	if v := r.Context().Value(userCtxKey); v != nil {
		if id, ok := v.(*Identity); ok {
			return id
		}
	}
	return nil
}

func apiErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	b, _ := json.Marshal(map[string]interface{}{
		"err": code, "msg": msg,
	})
	_, _ = w.Write(b)
}

func apiOK(w http.ResponseWriter, v map[string]interface{}) {
	if v == nil {
		v = map[string]interface{}{}
	}
	v["err"] = "ok"
	jsonResp(w, v)
}

func pageArgs(r *http.Request) (int, int) {
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || page < 1 {
		page = 1
	}
	size, err := strconv.Atoi(r.URL.Query().Get("size"))
	if err != nil || size < 1 || size > 100 {
		size = 20
	}
	return page, size
}
