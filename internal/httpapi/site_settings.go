package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

type siteBranding struct {
	Name         string `json:"name"`
	Tagline      string `json:"tagline"`
	Footer       string `json:"footer"`
	Notice       string `json:"notice"`
	NoticeFormat string `json:"noticeFormat,omitempty"`
}

func parseSiteBranding(m map[string]string) siteBranding {
	brand := siteBranding{Name: "WishingSkin"}
	if v := m["site_name"]; v != "" {
		brand.Name = v
	}
	if v, ok := m["site_tagline"]; ok {
		brand.Tagline = v
	}
	if v, ok := m["site_footer"]; ok {
		brand.Footer = v
	}
	if v, ok := m["site_notice_format"]; ok {
		brand.NoticeFormat = v
	}
	if v, ok := m["site_notice"]; ok {
		brand.Notice = v
	}
	return brand
}

func (a *Server) siteBranding(ctx context.Context) (siteBranding, error) {
	m, err := a.readSettingsMap(ctx, "site_name", "site_tagline", "site_footer", "site_notice", "site_notice_format")
	if err != nil {
		return siteBranding{Name: "WishingSkin"}, err
	}
	return parseSiteBranding(m), nil
}

func (a *Server) updateSiteBranding(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	var body siteBranding
	if !decode(w, r, &body) {
		return
	}
	if body.NoticeFormat != "" && body.NoticeFormat != "plain" && body.NoticeFormat != "markdown" {
		failure(w, 400, "公告格式无效")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Tagline = strings.TrimSpace(body.Tagline)
	body.Footer = strings.TrimSpace(body.Footer)
	body.Notice = strings.TrimSpace(body.Notice)
	if body.Name == "" || utf8.RuneCountInString(body.Name) > 64 || strings.ContainsAny(body.Name, "\r\n") {
		failure(w, 400, "站点名称须为 1–64 个字符且不能换行")
		return
	}
	if utf8.RuneCountInString(body.Tagline) > 200 || strings.ContainsAny(body.Tagline, "\r\n") {
		failure(w, 400, "站点简介最多 200 个字符且不能换行")
		return
	}
	if utf8.RuneCountInString(body.Footer) > 200 || strings.ContainsAny(body.Footer, "\r\n") {
		failure(w, 400, "页脚信息最多 200 个字符且不能换行")
		return
	}
	if utf8.RuneCountInString(body.Notice) > 1000 {
		failure(w, 400, "站点公告最多 1000 个字符")
		return
	}
	for _, value := range []string{body.Name, body.Tagline, body.Footer, body.Notice} {
		for _, char := range value {
			if unicode.IsControl(char) && char != '\n' && char != '\r' && char != '\t' {
				failure(w, 400, "站点文案不能包含控制字符")
				return
			}
		}
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	query := "INSERT INTO settings(setting_key,value) VALUES(?,?) ON CONFLICT(setting_key) DO UPDATE SET value=EXCLUDED.value"
	if a.s.Dialect == "mysql" {
		query = "INSERT INTO settings(setting_key,value) VALUES(?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)"
	}
	err := a.saveNoticeHistory(r.Context(), tx, body)
	for _, field := range []struct{ key, value string }{{"site_name", body.Name}, {"site_tagline", body.Tagline}, {"site_footer", body.Footer}, {"site_notice", body.Notice}, {"site_notice_format", body.NoticeFormat}} {
		if err != nil {
			break
		}
		var previous string
		readErr := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT value FROM settings WHERE setting_key=?"), field.key).Scan(&previous)
		if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
			err = readErr
			break
		}
		a.auditChange(r.Context(), field.key, previous, field.value)
		if _, err = tx.ExecContext(r.Context(), a.s.Bind(query), field.key, field.value); err != nil {
			break
		}
	}
	if err == nil {
		err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "settings.branding", "site", "branding")
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		failure(w, 503, "暂时无法保存站点设置")
		return
	}
	respond(w, 200, body)
}
