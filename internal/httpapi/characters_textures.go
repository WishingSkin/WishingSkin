package httpapi

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/WishingSkin/WishingSkin/internal/textureimport"
	sdk "github.com/WishingSkin/WishingSkin/pkg/plugin"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	maxTextureBytes = textureimport.MaxBytes
	maxUploadBody   = maxTextureBytes + (64 << 10)
	maxDescription  = 200
)

var (
	characterNamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{3,16}$`)
	recordIDPattern      = regexp.MustCompile(`^[a-f0-9]{32}$`)
)

type textureRecord struct {
	Category     string   `json:"category"`
	Tags         []string `json:"tags"`
	ReviewState  string   `json:"reviewState"`
	ReviewReason string   `json:"reviewReason"`
	ID           string   `json:"id"`
	FileHash     string   `json:"fileHash"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Kind         string   `json:"kind"`
	Model        string   `json:"model"`
	Public       bool     `json:"public"`
	Owned        bool     `json:"owned"`
	CreatedAt    int64    `json:"createdAt"`
}

func (a *Server) createCharacter(w http.ResponseWriter, r *http.Request) {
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
		ExpectedCost *int64 `json:"expectedCost"`
	}
	if !decode(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if !characterNamePattern.MatchString(name) {
		failure(w, 400, "角色名须为 3–16 位英文字母、数字或下划线")
		return
	}
	if decision := a.runTextHook(r.Context(), "character.create", u.ID, map[string]string{"name": name}); decision.Decision == "reject" {
		failure(w, 400, decision.Reason)
		return
	}
	ctx := r.Context()
	tx, err := a.s.DB.BeginTx(ctx, nil)
	if err != nil {
		failure(w, 503, "暂时无法创建角色")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(ctx, tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	limit, err := lockedEffectiveCharacterLimit(ctx, tx, a.s.Bind, u.ID)
	if err != nil {
		failure(w, 503, "暂时无法读取角色数量限制")
		return
	}
	var count int64
	if err := tx.QueryRowContext(ctx, a.s.Bind("SELECT COUNT(*) FROM characters WHERE user_id=?"), u.ID).Scan(&count); err != nil {
		failure(w, 503, "暂时无法创建角色")
		return
	}
	if count >= limit {
		failure(w, 409, fmt.Sprintf("当前角色上限为 %d 个", limit))
		return
	}
	id, err := randomID()
	if err != nil {
		failure(w, 500, "无法创建角色")
		return
	}
	uuid := offlinePlayerUUID(name)
	if err := a.chargePoints(ctx, tx, u.ID, "character", uuid, body.ExpectedCost); err != nil {
		pointError(w, err)
		return
	}
	if _, err := tx.ExecContext(ctx, a.s.Bind("INSERT INTO characters(id,user_id,uuid,name,name_key,model) VALUES(?,?,?,?,?,'default')"), id, u.ID, uuid, name, strings.ToLower(name)); err != nil {
		if uniqueViolation(err) {
			failure(w, 409, "这个角色名或 UUID 已被使用")
		} else {
			failure(w, 503, "暂时无法创建角色")
		}
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法创建角色")
		return
	}
	a.publishPluginEvent(r.Context(), "character.create", u.ID, uuid)
	respond(w, 201, Character{ID: id, UUID: uuid, Name: name, Model: "default"})
}

func (a *Server) updateCharacter(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if !characterNamePattern.MatchString(name) {
		failure(w, 400, "角色名须为 3–16 位英文字母、数字或下划线")
		return
	}
	if decision := a.runTextHook(r.Context(), "character.rename", u.ID, map[string]string{"name": name}); decision.Decision == "reject" {
		failure(w, 400, decision.Reason)
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		failure(w, 503, "暂时无法修改角色名")
		return
	}
	defer tx.Rollback()
	var uuid string
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT uuid FROM characters WHERE id=? AND user_id=? FOR UPDATE"), id, u.ID).Scan(&uuid)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "角色不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取角色")
		return
	}
	_, err = tx.ExecContext(r.Context(), a.s.Bind("UPDATE characters SET name=?,name_key=? WHERE id=? AND user_id=?"), name, strings.ToLower(name), id, u.ID)
	if err != nil {
		if uniqueViolation(err) {
			failure(w, 409, "这个角色名已被使用")
		} else {
			failure(w, 503, "暂时无法修改角色名")
		}
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法修改角色名")
		return
	}
	a.publishPluginEvent(r.Context(), "character.rename", u.ID, uuid)
	respond(w, 200, map[string]string{"name": name})
}

func (a *Server) deleteCharacter(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		failure(w, 503, "暂时无法删除角色")
		return
	}
	defer tx.Rollback()
	var uuid string
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT uuid FROM characters WHERE id=? AND user_id=? FOR UPDATE"), id, u.ID).Scan(&uuid)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "角色不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法删除角色")
		return
	}
	result, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM characters WHERE id=? AND user_id=?"), id, u.ID)
	if err != nil {
		failure(w, 503, "暂时无法删除角色")
		return
	}
	changed, err := result.RowsAffected()
	if err != nil {
		failure(w, 503, "暂时无法删除角色")
		return
	}
	if changed == 0 {
		failure(w, 404, "角色不存在")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法删除角色")
		return
	}
	a.publishPluginEvent(r.Context(), "character.delete", u.ID, uuid)
	w.WriteHeader(http.StatusNoContent)
}

func (a *Server) bindTexture(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	kind := r.PathValue("kind")
	var body struct {
		RecordID string  `json:"recordId"`
		Model    *string `json:"model"`
	}
	if !decode(w, r, &body) {
		return
	}
	a.bindCharacterTexture(w, r, u.ID, token, id, kind, body.RecordID, body.Model)
}

func (a *Server) bindCharacterTexture(w http.ResponseWriter, r *http.Request, userID int64, sessionToken string, id int64, kind, recordID string, modelPtr *string) {
	if kind != "skin" && kind != "cape" {
		failure(w, 404, "材质类型不存在")
		return
	}
	if recordID != "" && !recordIDPattern.MatchString(recordID) {
		failure(w, 400, "材质记录无效")
		return
	}
	if modelPtr != nil && (kind != "skin" || recordID == "" || (*modelPtr != "default" && *modelPtr != "slim")) {
		failure(w, 400, "请选择标准或纤细手臂模型")
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		failure(w, 503, "暂时无法应用材质")
		return
	}
	defer tx.Rollback()
	if sessionToken == "" {
		var banned bool
		err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT banned FROM users WHERE id=? FOR UPDATE"), userID).Scan(&banned)
		if errors.Is(err, sql.ErrNoRows) {
			failure(w, 404, "用户不存在")
			return
		}
		if err != nil {
			failure(w, 503, "暂时无法读取用户")
			return
		}
		if banned {
			failure(w, 403, "账号已被封禁")
			return
		}
	}
	if !a.lockCharacter(w, r, tx, id, userID) {
		return
	}
	fileHash, model := "", "default"
	if recordID != "" {
		var recordKind string
		var owner sql.NullInt64
		var public bool
		err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT r.file_hash,r.model,r.kind,r.owner_id,r.is_public FROM texture_records r JOIN textures f ON f.hash=r.file_hash WHERE r.record_id=? AND r.deleted=? AND f.deleted=? AND "+approvedRecordSQL+" FOR UPDATE"), recordID, false, false).Scan(&fileHash, &model, &recordKind, &owner, &public)
		if errors.Is(err, sql.ErrNoRows) {
			failure(w, 404, "找不到可应用的材质")
			return
		}
		if err != nil {
			failure(w, 503, "暂时无法读取材质")
			return
		}
		if recordKind != kind {
			failure(w, 404, "找不到可应用的材质")
			return
		}
		if !public && (!owner.Valid || owner.Int64 != userID) {
			var grants int
			err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM wardrobe WHERE user_id=? AND record_id=?"), userID, recordID).Scan(&grants)
			if err == nil && grants == 0 && !owner.Valid {
				err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM characters WHERE user_id=? AND (skin_hash=? OR cape_hash=?)"), userID, fileHash, fileHash).Scan(&grants)
			}
			if err != nil {
				failure(w, 503, "暂时无法读取材质权限")
				return
			}
			if grants == 0 {
				failure(w, 404, "找不到可应用的材质")
				return
			}
		}
	}
	if modelPtr != nil {
		model = *modelPtr
	}
	query := "UPDATE characters SET skin_hash=?,model=? WHERE id=? AND user_id=?"
	args := []any{fileHash, model, id, userID}
	if kind == "cape" {
		query = "UPDATE characters SET cape_hash=? WHERE id=? AND user_id=?"
		args = []any{fileHash, id, userID}
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind(query), args...); err != nil {
		failure(w, 503, "暂时无法应用材质")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法应用材质")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Server) listTextures(w http.ResponseWriter, r *http.Request) {
	u, _, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	where := " WHERE r.deleted=? AND f.deleted=? AND (r.owner_id=? OR (r.owner_id IS NULL AND r.file_hash IN (SELECT skin_hash FROM characters WHERE user_id=? UNION SELECT cape_hash FROM characters WHERE user_id=?)))"
	args := []any{false, false, u.ID, u.ID, u.ID}
	if kind := r.URL.Query().Get("kind"); kind != "" {
		if kind != "skin" && kind != "cape" {
			failure(w, 400, "材质类型无效")
			return
		}
		where += " AND r.kind=?"
		args = append(args, kind)
	}
	if query := strings.TrimSpace(r.URL.Query().Get("q")); query != "" {
		if utf8.RuneCountInString(query) > 255 {
			failure(w, 400, "搜索内容不能超过 255 个字符")
			return
		}
		where += " AND (POSITION(? IN r.name)>0 OR POSITION(? IN r.description)>0)"
		args = append(args, query, query)
	}
	page, size, paginated, ok := texturePagination(w, r)
	if !ok {
		return
	}
	var total int64
	tables := " FROM texture_records r JOIN textures f ON f.hash=r.file_hash LEFT JOIN texture_metadata m ON m.record_id=r.record_id"
	if paginated {
		if err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*)"+tables+where), args...).Scan(&total); err != nil {
			failure(w, 503, "暂时无法读取材质")
			return
		}
	}
	limit := ""
	if paginated {
		limit = " LIMIT ? OFFSET ?"
		args = append(args, size, (page-1)*size)
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind("SELECT r.record_id,r.file_hash,r.name,r.description,r.kind,r.model,r.is_public,r.owner_id,COALESCE(m.category,''),COALESCE(m.tags,'[]'),COALESCE(m.review_state,'approved'),COALESCE(m.review_reason,''),r.created_at FROM texture_records r JOIN textures f ON f.hash=r.file_hash LEFT JOIN texture_metadata m ON m.record_id=r.record_id"+where+" ORDER BY r.name,r.record_id"+limit), args...)
	if err != nil {
		failure(w, 503, "暂时无法读取材质")
		return
	}
	defer rows.Close()
	items := []textureRecord{}
	for rows.Next() {
		var item textureRecord
		var owner sql.NullInt64
		var tags string
		if err := rows.Scan(&item.ID, &item.FileHash, &item.Name, &item.Description, &item.Kind, &item.Model, &item.Public, &owner, &item.Category, &tags, &item.ReviewState, &item.ReviewReason, &item.CreatedAt); err != nil {
			failure(w, 503, "暂时无法读取材质")
			return
		}
		if err := json.Unmarshal([]byte(tags), &item.Tags); err != nil {
			failure(w, 503, "暂时无法读取材质")
			return
		}
		item.Owned = owner.Valid && owner.Int64 == u.ID
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		failure(w, 503, "暂时无法读取材质")
		return
	}
	if !paginated {
		total = int64(len(items))
	}
	respond(w, 200, map[string]any{"textures": items, "total": total, "page": page, "pageSize": size})
}

func (a *Server) uploadTexture(w http.ResponseWriter, r *http.Request) {
	if !a.uploadIPLimit.allow(r) {
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "上传请求过于频繁，请一分钟后重试")
		return
	}
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.uploadAccountLimit.allowKey(strconv.FormatInt(u.ID, 10)) {
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "上传请求过于频繁，请一分钟后重试")
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	select {
	case a.uploads <- struct{}{}:
		defer func() { <-a.uploads }()
	default:
		failure(w, 429, "正在处理其他上传，请稍后重试")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBody)
	// The entire bounded body fits in memory; no system temporary files are created.
	if err := r.ParseMultipartForm(maxUploadBody); err != nil {
		failure(w, 400, "上传请求无效或超过 8 MiB")
		return
	}
	kind := r.FormValue("kind")
	var expectedCost *int64
	if raw := r.FormValue("expectedCost"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 || parsed > 1_000_000_000 {
			failure(w, 400, "费用确认值无效")
			return
		}
		expectedCost = &parsed
	}
	if kind != "skin" && kind != "cape" {
		failure(w, 400, "请选择皮肤或披风")
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	description := strings.TrimSpace(r.FormValue("description"))
	category := strings.TrimSpace(r.FormValue("category"))
	rawTags := strings.Split(r.FormValue("tags"), ",")
	model := r.FormValue("model")
	isPublic := false
	if value := r.FormValue("isPublic"); value != "" {
		if value != "true" && value != "false" {
			failure(w, 400, "公开选项无效")
			return
		}
		isPublic = value == "true"
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		failure(w, 400, "请选择 PNG 文件")
		return
	}
	defer file.Close()
	rawBytes, err := io.ReadAll(io.LimitReader(file, maxTextureBytes+1))
	if err != nil || len(rawBytes) > maxTextureBytes {
		failure(w, 400, textureimport.ErrSize.Error())
		return
	}
	a.createTextureUpload(w, r, u.ID, token, textureUploadInput{
		Kind:         kind,
		Model:        model,
		Name:         name,
		Description:  description,
		Category:     category,
		Tags:         rawTags,
		IsPublic:     isPublic,
		ExpectedCost: expectedCost,
		RawFile:      rawBytes,
	})
}

func (a *Server) createTextureUpload(w http.ResponseWriter, r *http.Request, userID int64, sessionToken string, input textureUploadInput) {
	rec, status, errResp := a.createTextureRecordInternal(r, userID, sessionToken, input)
	if status != 0 {
		writeTextureUploadError(w, status, errResp)
		return
	}
	respond(w, 201, rec)
}

type textureUploadErr struct {
	message       string
	code          string
	pointsChanged bool
}

func writeTextureUploadError(w http.ResponseWriter, status int, errResp textureUploadErr) {
	switch {
	case errResp.pointsChanged:
		respond(w, status, map[string]any{"error": errResp.message, "pointsRulesChanged": true})
	case errResp.code != "":
		respond(w, status, map[string]string{"error": errResp.message, "code": errResp.code})
	default:
		failure(w, status, errResp.message)
	}
}

func capacityTextureUploadErr(msg string) textureUploadErr {
	if msg == "texture_account_capacity" || msg == "texture_site_capacity" {
		return textureUploadErr{message: "无法保存材质文件", code: msg}
	}
	return textureUploadErr{message: msg}
}

func (a *Server) createTextureRecordInternal(r *http.Request, userID int64, sessionToken string, input textureUploadInput) (textureRecord, int, textureUploadErr) {
	recs, status, errResp := a.createTextureRecordsBatchInternal(r, userID, sessionToken, []textureUploadInput{input})
	if status != 0 {
		return textureRecord{}, status, errResp
	}
	return recs[0], 0, textureUploadErr{}
}

func (a *Server) createTextureRecordsBatchInternal(r *http.Request, userID int64, sessionToken string, inputs []textureUploadInput) ([]textureRecord, int, textureUploadErr) {
	if len(inputs) == 0 {
		return nil, 0, textureUploadErr{}
	}
	type preparedUpload struct {
		input        textureUploadInput
		kind         string
		name         string
		description  string
		category     string
		tags         []string
		model        string
		data         []byte
		width        int
		height       int
		decodeErr    error
		hash         string
		size         int64
		hookDecision sdk.HookDecision
		recordID     string
		reviewState  string
		reviewReason string
	}
	prepared := make([]preparedUpload, 0, len(inputs))
	for _, input := range inputs {
		kind := input.Kind
		if kind != "skin" && kind != "cape" {
			return nil, 400, textureUploadErr{message: "请选择皮肤或披风"}
		}
		name := strings.TrimSpace(input.Name)
		if name == "" || utf8.RuneCountInString(name) > 255 {
			return nil, 400, textureUploadErr{message: "材质名称不能为空且不能超过 255 个字符"}
		}
		description := strings.TrimSpace(input.Description)
		if utf8.RuneCountInString(description) > maxDescription {
			return nil, 400, textureUploadErr{message: "材质描述不能超过 200 个字符"}
		}
		category := strings.TrimSpace(input.Category)
		tags, err := normalizeTextureTags(input.Tags)
		if err != nil {
			return nil, 400, textureUploadErr{message: "最多 10 个标签，每个 24 个字，仅使用文字、数字、空格、下划线或短横线"}
		}
		model := input.Model
		if kind == "cape" || model == "" {
			model = "default"
		} else if model != "default" && model != "slim" {
			return nil, 400, textureUploadErr{message: "请选择标准或纤细手臂模型"}
		}
		data, config, err := textureimport.DecodePNG(bytes.NewReader(input.RawFile))
		decodeErr := err
		if err != nil && !errors.Is(err, textureimport.ErrDimensions) {
			return nil, 400, textureUploadErr{message: err.Error()}
		}
		sum := sha256.Sum256(data)
		hash := hex.EncodeToString(sum[:])

		hookDecision := a.runTextureUploadHook(r.Context(), sdk.HookRequest{
			Scope:     "texture.upload",
			UserID:    userID,
			Fields:    map[string]string{"name": name, "description": description, "category": category},
			Kind:      kind,
			Model:     model,
			Tags:      tags,
			Width:     config.Width,
			Height:    config.Height,
			SizeBytes: int64(len(data)),
			SHA256:    hash,
		}, data)
		if hookDecision.Decision == "reject" {
			return nil, 400, textureUploadErr{message: hookDecision.Reason}
		}
		prepared = append(prepared, preparedUpload{
			input:        input,
			kind:         kind,
			name:         name,
			description:  description,
			category:     category,
			tags:         tags,
			model:        model,
			data:         data,
			width:        config.Width,
			height:       config.Height,
			decodeErr:    decodeErr,
			hash:         hash,
			size:         int64(len(data)),
			hookDecision: hookDecision,
		})
	}

	if sessionToken == "" {
		select {
		case a.uploads <- struct{}{}:
			defer func() { <-a.uploads }()
		default:
			return nil, 429, textureUploadErr{message: "正在处理其他上传，请稍后重试"}
		}
	}

	provider, err := a.objectStore(r.Context())
	if err != nil {
		return nil, 503, textureUploadErr{message: "无法保存材质文件"}
	}
	conn, releaseStorage, err := a.s.LeaseStorageConn(r.Context())
	if err != nil {
		return nil, 503, textureUploadErr{message: "存储正在维护，请稍后重试"}
	}
	storageReleased := false
	defer func() {
		if !storageReleased {
			releaseStorage()
		}
	}()
	for i := range prepared {
		recordID, err := randomUUID()
		if err != nil {
			return nil, 500, textureUploadErr{message: "无法创建材质记录"}
		}
		prepared[i].recordID = recordID
	}

	tx, err := conn.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, 503, textureUploadErr{message: "暂时无法保存材质记录"}
	}
	defer tx.Rollback()
	var mode string
	if err := tx.QueryRowContext(r.Context(), "SELECT value FROM settings WHERE setting_key='registration_mode' FOR UPDATE").Scan(&mode); err != nil {
		return nil, 503, textureUploadErr{message: "暂时无法读取内容设置"}
	}
	policy, err := readContentPolicy(r.Context(), tx)
	if err != nil {
		return nil, 503, textureUploadErr{message: "暂时无法读取内容设置"}
	}
	for i := range prepared {
		item := &prepared[i]
		_, err = textureimport.ValidatePNGForPolicy(item.kind, "", item.width, item.height, len(item.data), policy)
		if err == nil {
			err = item.decodeErr
		}
		if err != nil {
			return nil, 400, textureUploadErr{message: err.Error()}
		}
		if !policy.ValidCategory(item.category) {
			return nil, 400, textureUploadErr{message: "请选择有效分类"}
		}
		item.reviewState, item.reviewReason = "approved", ""
		if policy.ReviewUploads || item.hookDecision.Decision == "review" {
			item.reviewState = "pending"
			item.reviewReason = item.hookDecision.Reason
		}
	}
	if sessionToken != "" {
		if err := a.lockWebAccount(r.Context(), tx, userID, sessionToken); err != nil {
			if errors.Is(err, errCredentials) {
				return nil, 401, textureUploadErr{message: "请先登录"}
			}
			return nil, 503, textureUploadErr{message: "暂时无法读取用户"}
		}
	} else {
		var banned bool
		err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT banned FROM users WHERE id=? FOR UPDATE"), userID).Scan(&banned)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 404, textureUploadErr{message: "用户不存在"}
		}
		if err != nil {
			return nil, 503, textureUploadErr{message: "暂时无法读取用户"}
		}
		if banned {
			return nil, 403, textureUploadErr{message: "账号已被封禁"}
		}
	}

	dataByHash := make(map[string][]byte, len(prepared))
	sizeByHash := make(map[string]int64, len(prepared))
	uniqueHashes := make([]string, 0, len(prepared))
	var accountAddSize int64
	for _, item := range prepared {
		accountAddSize += item.size
		if _, seen := dataByHash[item.hash]; !seen {
			dataByHash[item.hash] = item.data
			sizeByHash[item.hash] = item.size
			uniqueHashes = append(uniqueHashes, item.hash)
		}
	}
	sort.Strings(uniqueHashes)

	existingByHash := make(map[string]bool, len(uniqueHashes))
	var siteAddSize int64
	for _, hash := range uniqueHashes {
		var deleted bool
		err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT deleted FROM textures WHERE hash=? FOR UPDATE"), hash).Scan(&deleted)
		existing := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, 503, textureUploadErr{message: "暂时无法读取材质文件记录"}
		}
		if deleted {
			return nil, 409, textureUploadErr{message: "这份材质文件已被停用"}
		}
		existingByHash[hash] = existing
		if !existing {
			siteAddSize += sizeByHash[hash]
		}
	}

	if status, msg := a.checkTextureBatchCapacityResult(r.Context(), tx, userID, accountAddSize, siteAddSize); status != 0 {
		return nil, status, capacityTextureUploadErr(msg)
	}

	rules, err := readPointRules(r.Context(), tx, true)
	if err != nil {
		return nil, 503, textureUploadErr{message: "积分操作暂不可用，请重试"}
	}
	uploadCost := rules.UploadCost
	if !rules.Enabled {
		uploadCost = 0
	}
	for _, item := range prepared {
		if item.input.ExpectedCost != nil && *item.input.ExpectedCost != uploadCost {
			return nil, 409, textureUploadErr{message: "积分规则已变化，请核对更新后的费用再提交", pointsChanged: true}
		}
	}
	if uploadCost > 0 {
		for _, item := range prepared {
			if err := a.recordPointChange(r.Context(), tx, userID, -uploadCost, "upload", item.recordID); err != nil {
				switch {
				case errors.Is(err, errPointsInsufficient):
					return nil, 402, textureUploadErr{message: "积分不足，无法完成操作"}
				case errors.Is(err, errPointsOverflow):
					return nil, 409, textureUploadErr{message: "积分余额已达上限"}
				default:
					return nil, 503, textureUploadErr{message: "积分操作暂不可用，请重试"}
				}
			}
		}
	}

	insertedHashes := make(map[string]bool, len(uniqueHashes))
	now := time.Now().Unix()
	for _, item := range prepared {
		if !existingByHash[item.hash] && !insertedHashes[item.hash] {
			if _, err := tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO textures(hash,name,kind,model,is_public,deleted) VALUES(?,?,?,?,?,?)"), item.hash, item.name, item.kind, item.model, false, false); err != nil {
				return nil, 503, textureUploadErr{message: "暂时无法保存材质文件记录"}
			}
			insertedHashes[item.hash] = true
		}
		if err := a.recordTextureIntegrity(r.Context(), tx, item.hash, item.size); err != nil {
			return nil, 503, textureUploadErr{message: "暂时无法保存材质文件记录"}
		}
		if _, err := tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO texture_records(record_id,file_hash,owner_id,name,description,kind,model,is_public,deleted,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)"), item.recordID, item.hash, userID, item.name, item.description, item.kind, item.model, item.input.IsPublic, false, now); err != nil {
			return nil, 503, textureUploadErr{message: "暂时无法保存材质记录"}
		}
		if err := a.putTextureMetadata(r.Context(), tx, item.recordID, item.category, item.tags, item.reviewState, item.reviewReason); err != nil {
			return nil, 503, textureUploadErr{message: "暂时无法保存材质信息"}
		}
	}

	var createdLocalFiles []string
	cleanupLocal := func() {
		for _, p := range createdLocalFiles {
			_ = os.Remove(p)
		}
	}
	for _, hash := range uniqueHashes {
		created, err := a.saveTextureFile(r.Context(), provider, hash, dataByHash[hash])
		if created && !existingByHash[hash] {
			createdLocalFiles = append(createdLocalFiles, filepath.Join(a.cfg.TextureDir, hash))
		}
		if err != nil {
			cleanupLocal()
			return nil, 503, textureUploadErr{message: "无法保存材质文件"}
		}
	}
	if err := tx.Commit(); err != nil {
		cleanupLocal()
		return nil, 503, textureUploadErr{message: "暂时无法保存材质记录"}
	}
	storageReleased = true
	releaseStorage()

	records := make([]textureRecord, 0, len(prepared))
	for _, item := range prepared {
		a.publishPluginEvent(r.Context(), "texture.upload", userID, item.recordID)
		records = append(records, textureRecord{
			ID:           item.recordID,
			FileHash:     item.hash,
			Name:         item.name,
			Description:  item.description,
			Kind:         item.kind,
			Model:        item.model,
			Public:       item.input.IsPublic,
			Owned:        true,
			Category:     item.category,
			Tags:         item.tags,
			ReviewState:  item.reviewState,
			ReviewReason: item.reviewReason,
			CreatedAt:    now,
		})
	}
	return records, 0, textureUploadErr{}
}

func (a *Server) updateAdminSettings(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	var body struct {
		CharacterLimit   *int64 `json:"characterLimit"`
		YggNonEmailLogin *bool  `json:"yggNonEmailLogin"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.CharacterLimit == nil && body.YggNonEmailLogin == nil {
		failure(w, 400, "请选择要保存的站点设置")
		return
	}
	if body.CharacterLimit != nil && *body.CharacterLimit < 1 {
		failure(w, 400, "角色数量上限至少为 1")
		return
	}
	query := "INSERT INTO settings(setting_key,value) VALUES(?,?) ON CONFLICT(setting_key) DO UPDATE SET value=EXCLUDED.value"
	if a.s.Dialect == "mysql" {
		query = "INSERT INTO settings(setting_key,value) VALUES(?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)"
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	if body.CharacterLimit != nil {
		var previous string
		err := tx.QueryRowContext(r.Context(), "SELECT value FROM settings WHERE setting_key='character_limit'").Scan(&previous)
		if err != nil {
			failure(w, 503, "暂时无法读取站点设置")
			return
		}
		nextValue := strconv.FormatInt(*body.CharacterLimit, 10)
		a.auditChange(r.Context(), "character_limit", previous, nextValue)
		if _, err = tx.ExecContext(r.Context(), a.s.Bind(query), "character_limit", nextValue); err != nil {
			failure(w, 503, "暂时无法保存站点设置")
			return
		}
		if err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "settings.character_limit", "site", "character_limit"); err != nil {
			failure(w, 503, "暂时无法保存站点设置")
			return
		}
	}
	if body.YggNonEmailLogin != nil {
		previousNonEmail, err := yggNonEmailLogin(r.Context(), tx)
		if err != nil {
			failure(w, 503, "暂时无法读取站点设置")
			return
		}
		if err = a.putSetting(r.Context(), tx, "ygg_non_email_login", *body.YggNonEmailLogin); err != nil {
			failure(w, 503, "暂时无法保存站点设置")
			return
		}
		if previousNonEmail != *body.YggNonEmailLogin {
			if err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "settings.yggdrasil", "site", "yggdrasil"); err != nil {
				failure(w, 503, "暂时无法保存站点设置")
				return
			}
		}
	}
	currentLimit, err := characterLimit(r.Context(), tx, a.s.Bind)
	if err == nil {
		var currentNonEmail bool
		currentNonEmail, err = yggNonEmailLogin(r.Context(), tx)
		if err == nil {
			if err = tx.Commit(); err == nil {
				respond(w, 200, map[string]any{"characterLimit": currentLimit, "yggNonEmailLogin": currentNonEmail})
				return
			}
		}
	}
	failure(w, 503, "暂时无法保存站点设置")
}

func (a *Server) validWriteRequest(w http.ResponseWriter, r *http.Request, token string) bool {
	if !a.sameOrigin(r) || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(csrf(token))) != 1 {
		failure(w, 403, "请求校验失败")
		return false
	}
	return true
}

func characterLimit(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, bind func(string) string) (int64, error) {
	var raw string
	err := q.QueryRowContext(ctx, bind("SELECT value FROM settings WHERE setting_key=?"), "character_limit").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 1, nil
	}
	if err != nil {
		return 0, err
	}
	limit, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || limit < 1 {
		return 0, errors.New("invalid character limit setting")
	}
	return limit, nil
}

func effectiveCharacterLimit(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, bind func(string) string, userID int64) (int64, error) {
	var override sql.NullInt64
	err := q.QueryRowContext(ctx, bind("SELECT character_limit FROM users WHERE id=?"), userID).Scan(&override)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if override.Valid && override.Int64 >= 1 {
		return override.Int64, nil
	}
	return characterLimit(ctx, q, bind)
}

func lockedEffectiveCharacterLimit(ctx context.Context, tx *sql.Tx, bind func(string) string, userID int64) (int64, error) {
	var override sql.NullInt64
	err := tx.QueryRowContext(ctx, bind("SELECT character_limit FROM users WHERE id=?"), userID).Scan(&override)
	if err != nil {
		return 0, err
	}
	if override.Valid && override.Int64 >= 1 {
		return override.Int64, nil
	}
	return lockedCharacterLimit(ctx, tx, bind)
}

func lockedCharacterLimit(ctx context.Context, tx *sql.Tx, bind func(string) string) (int64, error) {
	var raw string
	err := tx.QueryRowContext(ctx, bind("SELECT value FROM settings WHERE setting_key=? FOR UPDATE"), "character_limit").Scan(&raw)
	if err != nil {
		return 0, err
	}
	limit, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || limit < 1 {
		return 0, errors.New("invalid character limit setting")
	}
	return limit, nil
}

func lockUser(ctx context.Context, tx *sql.Tx, query string, id int64) error {
	var locked int64
	return tx.QueryRowContext(ctx, query, id).Scan(&locked)
}

func (a *Server) lockCharacter(w http.ResponseWriter, r *http.Request, tx *sql.Tx, id, userID int64) bool {
	var locked int64
	err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT id FROM characters WHERE id=? AND user_id=? FOR UPDATE"), id, userID).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "角色不存在")
		return false
	}
	if err != nil {
		failure(w, 503, "暂时无法读取角色")
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		failure(w, 400, "角色编号无效")
		return 0, false
	}
	return id, true
}

func randomID() (int64, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	// JSON consumers represent numbers as IEEE 754 doubles.
	id := int64(binary.BigEndian.Uint64(b[:]) & ((1 << 53) - 1))
	if id == 0 {
		return randomID()
	}
	return id, nil
}

func randomUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return hex.EncodeToString(b[:]), nil
}

// offlinePlayerUUID is Minecraft's UUID v3 compatibility algorithm used by
// Blessing Skin and the vanilla offline player profile convention.
func offlinePlayerUUID(name string) string {
	sum := md5.Sum([]byte("OfflinePlayer:" + name))
	sum[6] = sum[6]&0x0f | 0x30
	sum[8] = sum[8]&0x3f | 0x80
	return hex.EncodeToString(sum[:])
}

func uniqueViolation(err error) bool {
	var mysqlErr *mysqlDriver.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
		return true
	}
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
