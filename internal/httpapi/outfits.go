package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxOutfitsPerUser = 50

type outfitView struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	SkinRecordID     string `json:"skinRecordId"`
	SkinModel        string `json:"skinModel"`
	SkinHash         string `json:"skinHash"`
	SkinName         string `json:"skinName"`
	SkinModelDefault string `json:"skinModelDefault"`
	SkinAvailable    bool   `json:"skinAvailable"`
	CapeRecordID     string `json:"capeRecordId"`
	CapeHash         string `json:"capeHash"`
	CapeName         string `json:"capeName"`
	CapeAvailable    bool   `json:"capeAvailable"`
	CreatedAt        int64  `json:"createdAt"`
	UpdatedAt        int64  `json:"updatedAt"`
}

func (a *Server) registerOutfits() {
	a.mux.HandleFunc("GET /api/outfits", a.listOutfits)
	a.mux.HandleFunc("POST /api/outfits", a.createOutfit)
	a.mux.HandleFunc("PATCH /api/outfits/{id}", a.updateOutfit)
	a.mux.HandleFunc("DELETE /api/outfits/{id}", a.deleteOutfit)
	a.mux.HandleFunc("POST /api/outfits/{id}/apply", a.applyOutfit)
}

func validOutfitName(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 80 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", false
	}
	return name, true
}

func (a *Server) resolveOutfitTexture(ctx context.Context, q settingReader, userID int64, recordID, expectedKind string) (fileHash, model, name string, available bool, err error) {
	if recordID == "" {
		return "", "", "", false, nil
	}
	var owner sql.NullInt64
	var public, rDel, fDel bool
	var reviewState, recKind string
	err = q.QueryRowContext(ctx, a.s.Bind(
		"SELECT r.file_hash,r.model,r.name,r.kind,r.owner_id,r.is_public,r.deleted,f.deleted,COALESCE(m.review_state,'approved') "+
			"FROM texture_records r JOIN textures f ON f.hash=r.file_hash LEFT JOIN texture_metadata m ON m.record_id=r.record_id "+
			"WHERE r.record_id=?"), recordID).Scan(&fileHash, &model, &name, &recKind, &owner, &public, &rDel, &fDel, &reviewState)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", false, nil
	}
	if err != nil {
		return "", "", "", false, err
	}
	if rDel || fDel || recKind != expectedKind || reviewState != "approved" {
		return "", "", name, false, nil
	}
	if public || (owner.Valid && owner.Int64 == userID) {
		return fileHash, model, name, true, nil
	}
	var grants int
	err = q.QueryRowContext(ctx, a.s.Bind("SELECT COUNT(*) FROM wardrobe WHERE user_id=? AND record_id=?"), userID, recordID).Scan(&grants)
	if err != nil {
		return "", "", "", false, err
	}
	if grants > 0 {
		return fileHash, model, name, true, nil
	}
	return "", "", name, false, nil
}

func (a *Server) listOutfits(w http.ResponseWriter, r *http.Request) {
	u, _, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind(
		"SELECT outfit_id,name,skin_record_id,skin_model,cape_record_id,created_at,updated_at "+
			"FROM character_outfits WHERE user_id=? ORDER BY updated_at DESC,outfit_id DESC LIMIT ?"), u.ID, maxOutfitsPerUser)
	if err != nil {
		failure(w, 503, "暂时无法读取装扮套装")
		return
	}
	defer rows.Close()
	items := []outfitView{}
	for rows.Next() {
		var o outfitView
		if err := rows.Scan(&o.ID, &o.Name, &o.SkinRecordID, &o.SkinModel, &o.CapeRecordID, &o.CreatedAt, &o.UpdatedAt); err != nil {
			failure(w, 503, "暂时无法读取装扮套装")
			return
		}
		o.SkinRecordID = strings.TrimSpace(o.SkinRecordID)
		o.CapeRecordID = strings.TrimSpace(o.CapeRecordID)
		items = append(items, o)
	}
	if rows.Err() != nil {
		failure(w, 503, "暂时无法读取装扮套装")
		return
	}
	rows.Close()
	for i := range items {
		if items[i].SkinRecordID != "" {
			items[i].SkinHash, items[i].SkinModelDefault, items[i].SkinName, items[i].SkinAvailable, err = a.resolveOutfitTexture(r.Context(), a.s.DB, u.ID, items[i].SkinRecordID, "skin")
			if err != nil {
				failure(w, 503, "暂时无法读取装扮套装")
				return
			}
		}
		if items[i].CapeRecordID != "" {
			items[i].CapeHash, _, items[i].CapeName, items[i].CapeAvailable, err = a.resolveOutfitTexture(r.Context(), a.s.DB, u.ID, items[i].CapeRecordID, "cape")
			if err != nil {
				failure(w, 503, "暂时无法读取装扮套装")
				return
			}
		}
	}
	respond(w, 200, map[string]any{"outfits": items})
}

func (a *Server) createOutfit(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	var body struct {
		Name         string `json:"name"`
		SkinRecordID string `json:"skinRecordId"`
		SkinModel    string `json:"skinModel"`
		CapeRecordID string `json:"capeRecordId"`
	}
	if !decode(w, r, &body) {
		return
	}
	name, ok := validOutfitName(body.Name)
	if !ok {
		failure(w, 400, "套装名称须为 1–80 个字符且不能包含控制字符")
		return
	}
	skinID := strings.TrimSpace(body.SkinRecordID)
	capeID := strings.TrimSpace(body.CapeRecordID)
	skinModel := strings.TrimSpace(body.SkinModel)
	if skinID == "" && capeID == "" {
		failure(w, 400, "请至少选择皮肤或披风")
		return
	}
	if (skinID != "" && !recordIDPattern.MatchString(skinID)) || (capeID != "" && !recordIDPattern.MatchString(capeID)) {
		failure(w, 400, "材质记录无效")
		return
	}
	if skinModel != "" && skinModel != "default" && skinModel != "slim" {
		failure(w, 400, "手臂模型无效")
		return
	}
	if skinID == "" {
		skinModel = ""
	}
	tx, err := a.s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		failure(w, 503, "暂时无法保存装扮套装")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	var count int
	if err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM character_outfits WHERE user_id=?"), u.ID).Scan(&count); err != nil {
		failure(w, 503, "暂时无法保存装扮套装")
		return
	}
	if count >= maxOutfitsPerUser {
		failure(w, 409, "装扮套装数量已达上限（50 套）")
		return
	}
	out := outfitView{Name: name, SkinRecordID: skinID, SkinModel: skinModel, CapeRecordID: capeID}
	if skinID != "" {
		h, dm, nm, ok, rErr := a.resolveOutfitTexture(r.Context(), tx, u.ID, skinID, "skin")
		if rErr != nil {
			failure(w, 503, "暂时无法读取材质")
			return
		}
		if !ok {
			failure(w, 404, "找不到可用的皮肤材质")
			return
		}
		out.SkinHash, out.SkinModelDefault, out.SkinName, out.SkinAvailable = h, dm, nm, true
	}
	if capeID != "" {
		h, _, nm, ok, rErr := a.resolveOutfitTexture(r.Context(), tx, u.ID, capeID, "cape")
		if rErr != nil {
			failure(w, 503, "暂时无法读取材质")
			return
		}
		if !ok {
			failure(w, 404, "找不到可用的披风材质")
			return
		}
		out.CapeHash, out.CapeName, out.CapeAvailable = h, nm, true
	}
	id, err := randomUUID()
	if err != nil {
		failure(w, 500, "无法创建装扮套装")
		return
	}
	now := time.Now().Unix()
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO character_outfits(outfit_id,user_id,name,skin_record_id,skin_model,cape_record_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)"), id, u.ID, name, skinID, skinModel, capeID, now, now); err != nil {
		failure(w, 503, "暂时无法保存装扮套装")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法保存装扮套装")
		return
	}
	out.ID, out.CreatedAt, out.UpdatedAt = id, now, now
	respond(w, 201, out)
}

func (a *Server) updateOutfit(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	id := r.PathValue("id")
	if !recordIDPattern.MatchString(id) {
		failure(w, 404, "装扮套装不存在")
		return
	}
	var body struct {
		Name         *string `json:"name"`
		SkinRecordID *string `json:"skinRecordId"`
		SkinModel    *string `json:"skinModel"`
		CapeRecordID *string `json:"capeRecordId"`
	}
	if !decode(w, r, &body) {
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		failure(w, 503, "暂时无法修改装扮套装")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	var out outfitView
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT outfit_id,name,skin_record_id,skin_model,cape_record_id,created_at,updated_at FROM character_outfits WHERE outfit_id=? AND user_id=? FOR UPDATE"), id, u.ID).
		Scan(&out.ID, &out.Name, &out.SkinRecordID, &out.SkinModel, &out.CapeRecordID, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "装扮套装不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法修改装扮套装")
		return
	}
	out.SkinRecordID = strings.TrimSpace(out.SkinRecordID)
	out.CapeRecordID = strings.TrimSpace(out.CapeRecordID)
	if body.Name != nil {
		name, ok := validOutfitName(*body.Name)
		if !ok {
			failure(w, 400, "套装名称须为 1–80 个字符且不能包含控制字符")
			return
		}
		out.Name = name
	}
	if body.SkinRecordID != nil {
		out.SkinRecordID = strings.TrimSpace(*body.SkinRecordID)
	}
	if body.SkinModel != nil {
		out.SkinModel = strings.TrimSpace(*body.SkinModel)
	}
	if body.CapeRecordID != nil {
		out.CapeRecordID = strings.TrimSpace(*body.CapeRecordID)
	}
	if out.SkinRecordID == "" && out.CapeRecordID == "" {
		failure(w, 400, "请至少选择皮肤或披风")
		return
	}
	if (out.SkinRecordID != "" && !recordIDPattern.MatchString(out.SkinRecordID)) || (out.CapeRecordID != "" && !recordIDPattern.MatchString(out.CapeRecordID)) {
		failure(w, 400, "材质记录无效")
		return
	}
	if out.SkinModel != "" && out.SkinModel != "default" && out.SkinModel != "slim" {
		failure(w, 400, "手臂模型无效")
		return
	}
	if out.SkinRecordID == "" {
		out.SkinModel = ""
	}
	if out.SkinRecordID != "" {
		h, dm, nm, ok, rErr := a.resolveOutfitTexture(r.Context(), tx, u.ID, out.SkinRecordID, "skin")
		if rErr != nil {
			failure(w, 503, "暂时无法读取材质")
			return
		}
		if !ok {
			failure(w, 404, "找不到可用的皮肤材质")
			return
		}
		out.SkinHash, out.SkinModelDefault, out.SkinName, out.SkinAvailable = h, dm, nm, true
	}
	if out.CapeRecordID != "" {
		h, _, nm, ok, rErr := a.resolveOutfitTexture(r.Context(), tx, u.ID, out.CapeRecordID, "cape")
		if rErr != nil {
			failure(w, 503, "暂时无法读取材质")
			return
		}
		if !ok {
			failure(w, 404, "找不到可用的披风材质")
			return
		}
		out.CapeHash, out.CapeName, out.CapeAvailable = h, nm, true
	}
	out.UpdatedAt = time.Now().Unix()
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("UPDATE character_outfits SET name=?,skin_record_id=?,skin_model=?,cape_record_id=?,updated_at=? WHERE outfit_id=? AND user_id=?"), out.Name, out.SkinRecordID, out.SkinModel, out.CapeRecordID, out.UpdatedAt, id, u.ID); err != nil {
		failure(w, 503, "暂时无法修改装扮套装")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法修改装扮套装")
		return
	}
	respond(w, 200, out)
}

func (a *Server) deleteOutfit(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	id := r.PathValue("id")
	if !recordIDPattern.MatchString(id) {
		failure(w, 404, "装扮套装不存在")
		return
	}
	res, err := a.s.DB.ExecContext(r.Context(), a.s.Bind("DELETE FROM character_outfits WHERE outfit_id=? AND user_id=?"), id, u.ID)
	if err != nil {
		failure(w, 503, "暂时无法删除装扮套装")
		return
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		failure(w, 404, "装扮套装不存在")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Server) applyOutfit(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	id := r.PathValue("id")
	if !recordIDPattern.MatchString(id) {
		failure(w, 404, "装扮套装不存在")
		return
	}
	var body struct {
		CharacterID any  `json:"characterId"`
		ClearUnset  bool `json:"clearUnset"`
	}
	if !decode(w, r, &body) {
		return
	}
	charID, ok := parseOptionalPositiveID(body.CharacterID)
	if !ok || charID < 1 {
		failure(w, 400, "请选择有效的角色")
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		failure(w, 503, "暂时无法应用装扮套装")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	var c Character
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT id,uuid,name,skin_hash,cape_hash,model FROM characters WHERE id=? AND user_id=? FOR UPDATE"), charID, u.ID).
		Scan(&c.ID, &c.UUID, &c.Name, &c.SkinHash, &c.CapeHash, &c.Model)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "角色不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取角色")
		return
	}
	var skinID, skinModel, capeID string
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT skin_record_id,skin_model,cape_record_id FROM character_outfits WHERE outfit_id=? AND user_id=?"), id, u.ID).
		Scan(&skinID, &skinModel, &capeID)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "装扮套装不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取装扮套装")
		return
	}
	skinID = strings.TrimSpace(skinID)
	capeID = strings.TrimSpace(capeID)
	if skinID != "" {
		h, dm, _, avail, rErr := a.resolveOutfitTexture(r.Context(), tx, u.ID, skinID, "skin")
		if rErr != nil {
			failure(w, 503, "暂时无法校验皮肤材质")
			return
		}
		if !avail {
			failure(w, 409, "套装中的皮肤已失效、未公开或未通过审核")
			return
		}
		c.SkinHash = h
		if skinModel != "" {
			c.Model = skinModel
		} else {
			c.Model = dm
		}
	} else if body.ClearUnset {
		c.SkinHash = ""
		c.Model = "default"
	}
	if capeID != "" {
		h, _, _, avail, rErr := a.resolveOutfitTexture(r.Context(), tx, u.ID, capeID, "cape")
		if rErr != nil {
			failure(w, 503, "暂时无法校验披风材质")
			return
		}
		if !avail {
			failure(w, 409, "套装中的披风已失效、未公开或未通过审核")
			return
		}
		c.CapeHash = h
	} else if body.ClearUnset {
		c.CapeHash = ""
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("UPDATE characters SET skin_hash=?,cape_hash=?,model=? WHERE id=? AND user_id=?"), c.SkinHash, c.CapeHash, c.Model, c.ID, u.ID); err != nil {
		failure(w, 503, "暂时无法应用装扮套装")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法应用装扮套装")
		return
	}
	respond(w, 200, c)
}
