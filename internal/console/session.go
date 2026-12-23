package console

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cookieName    = "blobyard_session"
	csrfHeader    = "X-Blobyard-CSRF"
	sessionLength = 12 * time.Hour
	maxFailures   = 5
	lockLength    = time.Minute
)

type session struct {
	csrf    string
	expires time.Time
}

type failures struct {
	count int
	until time.Time
}

// sessions fica só na memória: reiniciar o blobyard encerra todas.
type sessions struct {
	now func() time.Time

	mutex   sync.Mutex
	byToken map[string]session
	// byAddress conta senhas erradas por endereço. Atrás de um proxy, todos dividem o mesmo.
	byAddress map[string]failures
}

func newSessions() *sessions {
	return &sessions{now: time.Now, byToken: map[string]session{}, byAddress: map[string]failures{}}
}

// attempt devolve quanto falta se o endereço está travado; senão, conta a senha errada. Conferir e
// contar sob a mesma trava impede que tentativas em paralelo passem todas.
func (s *sessions) attempt(address string, isRight bool) time.Duration {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	for known, found := range s.byAddress {
		if s.now().After(found.until) {
			delete(s.byAddress, known)
		}
	}
	found := s.byAddress[address]
	if found.count >= maxFailures {
		return found.until.Sub(s.now())
	}
	if !isRight {
		s.byAddress[address] = failures{count: found.count + 1, until: s.now().Add(lockLength)}
	}
	return 0
}

func (s *sessions) open(address string) (token string, opened session) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	delete(s.byAddress, address)
	for known, found := range s.byToken {
		if s.now().After(found.expires) {
			delete(s.byToken, known)
		}
	}
	token = rand.Text()
	opened = session{csrf: rand.Text(), expires: s.now().Add(sessionLength)}
	s.byToken[token] = opened
	return token, opened
}

func (s *sessions) find(r *http.Request) (token string, found session, isValid bool) {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return "", session{}, false
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	found, exists := s.byToken[cookie.Value]
	if !exists || s.now().After(found.expires) {
		return "", session{}, false
	}
	return cookie.Value, found, true
}

func (s *sessions) close(token string) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	delete(s.byToken, token)
}

func isSame(given, wanted string) bool {
	left, right := sha256.Sum256([]byte(given)), sha256.Sum256([]byte(wanted))
	return subtle.ConstantTimeCompare(left[:], right[:]) == 1
}

func sessionCookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     cookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) error {
	if r.Header.Get(csrfHeader) == "" {
		return errForbidden
	}
	address, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		address = r.RemoteAddr
	}
	var given struct{ AccessKey, SecretKey string }
	if err := readJSON(w, r, &given); err != nil {
		return err
	}
	isKey, isSecret := isSame(given.AccessKey, s.settings.AccessKey), isSame(given.SecretKey, s.settings.Secret)
	if wait := s.sessions.attempt(address, isKey && isSecret); wait > 0 {
		seconds := int(wait/time.Second) + 1
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		return &failure{status: http.StatusTooManyRequests, message: "Muitas senhas erradas. Tente de novo em " + strconv.Itoa(seconds) + " segundos."}
	}
	if !isKey || !isSecret {
		return &failure{status: http.StatusUnauthorized, message: "Chave ou segredo não conferem. O console só aceita a chave raiz."}
	}

	token, opened := s.sessions.open(address)
	http.SetCookie(w, sessionCookie(r, token, int(sessionLength/time.Second)))
	s.writeSession(w, r, opened)
	return nil
}

// currentSession responde 204 sem sessão: um 401 aqui viraria erro no console do navegador em toda primeira visita.
func (s *Server) currentSession(w http.ResponseWriter, r *http.Request) error {
	_, found, isValid := s.sessions.find(r)
	if !isValid {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	s.writeSession(w, r, found)
	return nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	token, _, _ := s.sessions.find(r)
	s.sessions.close(token)
	http.SetCookie(w, sessionCookie(r, "", -1))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) writeSession(w http.ResponseWriter, r *http.Request, opened session) {
	writeJSON(w, http.StatusOK, map[string]any{
		"csrf":      opened.csrf,
		"accessKey": s.settings.AccessKey,
		"region":    s.settings.Region,
		"endpoint":  s.apiAddress(r),
	})
}

// apiAddress supõe a API S3 no mesmo nome por onde o console foi aberto. Atrás de um proxy isso
// pode estar errado, e por isso a tela do link assinado deixa trocar.
func (s *Server) apiAddress(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	return scheme + "://" + net.JoinHostPort(strings.Trim(host, "[]"), s.settings.APIPort)
}
