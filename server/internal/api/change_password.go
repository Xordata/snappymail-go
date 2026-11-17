package api

import (
	"bytes"
	"os/exec"
	"regexp"
	"strings"

	"smgo/internal/imapx"
)

// Native replacement of the change-password plugin backend (user asked to
// exclude the PHP plugin entirely): the original plugin JS in the settings UI
// posts Action=PluginChangePassword {PrevPassword, NewPassword}; we verify the
// old password against IMAP, then run the configured shell command
// ([security] change_password_command, {email} substituted, new password on
// stdin). Exit code 0 -> success popup; non-zero -> "could not save" error.
// After success the session password is refreshed; if the server no longer
// accepts the new password ("maddy killed the session"), the session is
// dropped so the SPA falls back to the login screen.

const (
	NotifCouldNotSaveNewPassword  = 130
	NotifCurrentPasswordIncorrect = 131
	NotifNewPasswordShort         = 132
	NotifNewPasswordWeak          = 133
)

var pwClasses = []*regexp.Regexp{
	regexp.MustCompile(`[^0-9A-Za-z]+`),
	regexp.MustCompile(`[0-9]+`),
	regexp.MustCompile(`[A-Z]+`),
	regexp.MustCompile(`[a-z]+`),
}

// passStrength ports getPassStrength from ChangePasswordUserSettings.js.
func passStrength(v string) int {
	runes := []byte(v)
	s := 0.0
	for i := len(v) - 1; i >= 0; i-- {
		next := byte(0)
		hasNext := i+1 < len(v)
		if hasNext {
			next = runes[i+1]
		}
		if !hasNext || runes[i] != next {
			s += 1
		} else {
			s -= 0.5
		}
	}
	c := 0
	for _, re := range pwClasses {
		m := re.FindAllString(v, -1)
		if len(m) > 0 {
			c++
			for _, tok := range m {
				if len(tok) < 5 {
					s++
				}
			}
		}
	}
	res := s * float64(c) * 1.5
	if res < 0 {
		res = 0
	}
	if mx := len(v) * 8; mx < 100 && res > float64(mx) {
		res = float64(mx)
	}
	if res > 100 {
		res = 100
	}
	return int(res)
}

func (s *Server) pluginCfgInt(name, key string, def int) int {
	for _, p := range s.Assets.Plugins {
		if p.Name != name {
			continue
		}
		switch v := p.Config[key].(type) {
		case int:
			return v
		case float64:
			return int(v)
		}
	}
	return def
}

func (s *Server) imapCheckPassword(acc *Account, password string) error {
	dom := s.Domains.Resolve(acc.Email)
	if dom == nil {
		return errNoAuth
	}
	conn := s.applyHostOverride(dom.IMAP)
	cl, err := imapx.Dial(conn, imapLoginName(acc.Email, conn), password, s.Cfg.VerifyCertificate)
	if err == nil {
		cl.Close()
	}
	return err
}

// DoPluginChangePassword handles Action=PluginChangePassword (pluginRemoteRequest).
func (s *Server) DoPluginChangePassword(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	prev := c.paramStr("PrevPassword")
	newPass := c.paramStr("NewPassword")
	if prev == "" || newPass == "" {
		return nil, &APIError{NotifInvalidInput, "Invalid input argument"}
	}

	// 1) current password must actually work
	if err := s.imapCheckPassword(acc, prev); err != nil {
		return nil, &APIError{NotifCurrentPasswordIncorrect, "Current password incorrect"}
	}

	// 2) policy checks mirroring the plugin
	if minLen := s.pluginCfgInt("change-password", "pass_min_length", 10); len(newPass) < minLen {
		return nil, &APIError{NotifNewPasswordShort, "Password is too short"}
	}
	if minStr := s.pluginCfgInt("change-password", "pass_min_strength", 70); passStrength(newPass) < minStr {
		return nil, &APIError{NotifNewPasswordWeak, "Password is too easy"}
	}

	// 3) shell command: {email} substituted, new password on stdin.
	// Defense-in-depth: the email comes from an IMAP-authenticated session,
	// but it is interpolated into a shell string — refuse anything that is not
	// a plain address (no metacharacters can reach sh -c).
	if !regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+$`).MatchString(acc.Email) {
		return nil, &APIError{NotifCouldNotSaveNewPassword, "Could not save new password"}
	}
	cmdStr := strings.ReplaceAll(s.Cfg.ChangePasswordCommand, "{email}", acc.Email)
	if strings.TrimSpace(cmdStr) == "" {
		return nil, &APIError{NotifCouldNotSaveNewPassword, "Could not save new password"}
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("sh", "-c", cmdStr)
	cmd.Stdin = strings.NewReader(newPass)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = append(cmd.Environ(),
		"SM_EMAIL="+acc.Email, "SM_USER="+acc.Login, "SM_DOMAIN="+acc.Domain)
	if err := cmd.Run(); err != nil {
		return nil, &APIError{NotifCouldNotSaveNewPassword, "Could not save new password"}
	}

	// 4) refresh in-memory session credentials + sign-me blob
	if c.Sess != nil {
		c.Sess.Password = newPass
		if _, ckErr := c.R.Cookie(signMeCookie); ckErr == nil {
			s.SetSignMeToken(c.W, c.R, c.Sess)
		}
	}

	// 5) "if maddy did not kill the session — continue, else bounce to login"
	if c.Sess != nil {
		if err := s.imapCheckPassword(acc, newPass); err != nil {
			s.sessions.Delete(c.Sess.ID)
			SetCookie(c.W, "smaccount", "0", -1, s.Cfg.CookieSameSite, s.cookieSecure(c.R))
		}
	}
	return true, nil
}
