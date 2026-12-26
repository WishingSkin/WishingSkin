package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/WishingSkin/WishingSkin/internal/store"
)

var collectionSlugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

type creatorProfileView struct {
	ID                  string `json:"id"`
	Nickname            string `json:"nickname"`
	JoinedAt            int64  `json:"joinedAt"`
	AvatarMode          string `json:"avatarMode"`
	AvatarCharacterUUID string `json:"avatarCharacterUUID"`
	AvatarURL           string `json:"avatarUrl"`
	PublicTextureCount  int64  `json:"publicTextureCount"`
	TotalLikes          int64  `json:"totalLikes"`
	TotalCollections    int64  `json:"totalCollections"`
}

type collectionView struct {
	ID            string `json:"id"`
	Slug          string `json:"slug"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	CoverRecordID string `json:"coverRecordId"`
	CoverFileHash string `json:"coverFileHash"`
	CoverKind     string `json:"coverKind"`
	CoverModel    string `json:"coverModel"`
	IsFeatured    bool   `json:"isFeatured"`
	SortOrder     int    `json:"sortOrder"`
	ItemCount     int64  `json:"itemCount"`
	CreatedAt     int64  `json:"createdAt"`
	UpdatedAt     int64  `json:"updatedAt"`
}

func (a *Server) registerCreatorsAndCollections() {
	a.mux.HandleFunc("GET /api/creators/{id}", a.publicCreatorProfile)
	a.mux.HandleFunc("GET /api/collections", a.listPublicCollections)
	a.mux.HandleFunc("GET /api/collections/{slug}", a.getPublicCollection)
	a.mux.HandleFunc("GET /api/admin/collections", a.adminListCollections)
	a.mux.HandleFunc("POST /api/admin/collections", a.adminCreateCollection)
	a.mux.HandleFunc("POST /api/admin/collections/{id}/items", a.adminAddCollectionItem)
	a.mux.HandleFunc("PATCH /api/admin/collections/{id}", a.adminUpdateCollection)
	a.mux.HandleFunc("DELETE /api/admin/collections/{id}", a.adminDeleteCollection)
}

func (a *Server) publicCreatorProfile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		failure(w, 404, "创作者不存在")
		return
	}
	var out creatorProfileView
	err = a.s.DB.QueryRowContext(r.Context(), a.s.Bind(
		"SELECT u.nickname,u.created_at,COALESCE(p.avatar_mode,'default'),COALESCE(p.character_uuid,'') "+
			"FROM users u LEFT JOIN user_profiles p ON p.user_id=u.id WHERE u.id=? AND u.banned=FALSE"), id).
		Scan(&out.Nickname, &out.JoinedAt, &out.AvatarMode, &out.AvatarCharacterUUID)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "创作者不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取创作者主页")
		return
	}
	out.ID = strconv.FormatInt(id, 10)
	out.AvatarURL = "/api/avatars/" + out.ID + ".png"

	err = a.s.DB.QueryRowContext(r.Context(), a.s.Bind(
		"SELECT COUNT(*) "+
			"FROM texture_records r JOIN textures f ON f.hash=r.file_hash "+
			"WHERE r.owner_id=? AND r.deleted=FALSE AND f.deleted=FALSE AND r.is_public=TRUE AND "+approvedRecordSQL), id).
		Scan(&out.PublicTextureCount)
	if err != nil {
		failure(w, 503, "暂时无法读取创作者统计")
		return
	}
	err = a.s.DB.QueryRowContext(r.Context(), a.s.Bind(
		"SELECT COUNT(*) "+
			"FROM texture_likes l JOIN texture_records r ON r.record_id=l.record_id JOIN textures f ON f.hash=r.file_hash "+
			"WHERE r.owner_id=? AND r.deleted=FALSE AND f.deleted=FALSE AND r.is_public=TRUE AND "+approvedRecordSQL), id).
		Scan(&out.TotalLikes)
	if err != nil {
		failure(w, 503, "暂时无法读取创作者统计")
		return
	}
	err = a.s.DB.QueryRowContext(r.Context(), a.s.Bind(
		"SELECT COUNT(*) "+
			"FROM wardrobe w JOIN texture_records r ON r.record_id=w.record_id JOIN textures f ON f.hash=r.file_hash "+
			"WHERE r.owner_id=? AND r.deleted=FALSE AND f.deleted=FALSE AND r.is_public=TRUE AND "+approvedRecordSQL), id).
		Scan(&out.TotalCollections)
	if err != nil {
		failure(w, 503, "暂时无法读取创作者统计")
		return
	}
	respond(w, 200, out)
}

const collectionSelectSQL = "SELECT c.collection_id,c.slug,c.title,c.description,c.cover_record_id," +
	"CASE WHEN cf.hash IS NOT NULL THEN r.file_hash ELSE '' END," +
	"CASE WHEN cf.hash IS NOT NULL THEN r.kind ELSE '' END," +
	"CASE WHEN cf.hash IS NOT NULL THEN r.model ELSE '' END," +
	"c.is_featured,c.sort_order," +
	"(SELECT COUNT(*) FROM texture_collection_items i JOIN texture_records ir ON ir.record_id=i.record_id JOIN textures f ON f.hash=ir.file_hash WHERE i.collection_id=c.collection_id AND ir.deleted=FALSE AND f.deleted=FALSE AND ir.is_public=TRUE AND " +
	"NOT EXISTS (SELECT 1 FROM texture_metadata review_meta WHERE review_meta.record_id=ir.record_id AND review_meta.review_state<>'approved'))," +
	"c.created_at,c.updated_at FROM texture_collections c " +
	"LEFT JOIN texture_records r ON r.record_id=c.cover_record_id AND r.deleted=FALSE AND r.is_public=TRUE AND " + approvedRecordSQL + " " +
	"LEFT JOIN textures cf ON cf.hash=r.file_hash AND cf.deleted=FALSE "

func scanCollection(row interface{ Scan(...any) error }) (collectionView, error) {
	var v collectionView
	err := row.Scan(&v.ID, &v.Slug, &v.Title, &v.Description, &v.CoverRecordID, &v.CoverFileHash, &v.CoverKind, &v.CoverModel, &v.IsFeatured, &v.SortOrder, &v.ItemCount, &v.CreatedAt, &v.UpdatedAt)
	if err == nil {
		v.CoverRecordID = strings.TrimSpace(v.CoverRecordID)
	}
	return v, err
}

func (a *Server) listPublicCollections(w http.ResponseWriter, r *http.Request) {
	where := ""
	if r.URL.Query().Get("featured") == "true" {
		where = " WHERE c.is_featured=TRUE"
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind(collectionSelectSQL+where+" ORDER BY c.is_featured DESC,c.sort_order ASC,c.created_at DESC LIMIT 100"))
	if err != nil {
		failure(w, 503, "暂时无法读取精选合集")
		return
	}
	defer rows.Close()
	items := []collectionView{}
	for rows.Next() {
		v, err := scanCollection(rows)
		if err != nil {
			failure(w, 503, "暂时无法读取精选合集")
			return
		}
		items = append(items, v)
	}
	if rows.Err() != nil {
		failure(w, 503, "暂时无法读取精选合集")
		return
	}
	respond(w, 200, map[string]any{"collections": items})
}

func (a *Server) getPublicCollection(w http.ResponseWriter, r *http.Request) {
	slug := strings.ToLower(strings.TrimSpace(r.PathValue("slug")))
	if !collectionSlugPattern.MatchString(slug) || len(slug) > 64 {
		failure(w, 404, "合集不存在")
		return
	}
	col, err := scanCollection(a.s.DB.QueryRowContext(r.Context(), a.s.Bind(collectionSelectSQL+" WHERE c.slug=?"), slug))
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "合集不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取合集")
		return
	}
	page, size := 1, 24
	if raw := r.URL.Query().Get("page"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 1000000 {
			failure(w, 400, "分页参数无效")
			return
		}
		page = n
	}
	if raw := r.URL.Query().Get("pageSize"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 60 {
			failure(w, 400, "分页参数无效")
			return
		}
		size = n
	}
	where := " JOIN texture_collection_items ci ON ci.record_id=r.record_id WHERE ci.collection_id=? AND r.deleted=? AND f.deleted=? AND r.is_public=? AND " + approvedRecordSQL
	args := []any{col.ID, false, false, true}
	var total int64
	if err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*)"+libraryTables+where), args...).Scan(&total); err != nil {
		failure(w, 503, "暂时无法读取合集材质")
		return
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind("SELECT "+libraryColumns+libraryTables+where+" ORDER BY ci.sort_order ASC,ci.added_at DESC,r.record_id DESC LIMIT ? OFFSET ?"), append(args, size, (page-1)*size)...)
	if err != nil {
		failure(w, 503, "暂时无法读取合集材质")
		return
	}
	defer rows.Close()
	items := []libraryRecord{}
	for rows.Next() {
		var item libraryRecord
		if err := scanLibraryRecord(rows, &item, false); err != nil {
			failure(w, 503, "暂时无法读取合集材质")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		failure(w, 503, "暂时无法读取合集材质")
		return
	}
	rows.Close()
	pointers := make([]*libraryRecord, len(items))
	for i := range items {
		pointers[i] = &items[i]
	}
	if !a.libraryMembership(w, r, pointers) {
		return
	}
	respond(w, 200, map[string]any{"collection": col, "textures": items, "total": total, "page": page, "pageSize": size})
}

func (a *Server) adminListCollections(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminRead(w, r); !ok {
		return
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind(collectionSelectSQL+" ORDER BY c.is_featured DESC,c.sort_order ASC,c.created_at DESC LIMIT 200"))
	if err != nil {
		failure(w, 503, "暂时无法读取合集列表")
		return
	}
	defer rows.Close()
	items := []collectionView{}
	for rows.Next() {
		v, err := scanCollection(rows)
		if err != nil {
			failure(w, 503, "暂时无法读取合集列表")
			return
		}
		items = append(items, v)
	}
	if rows.Err() != nil {
		failure(w, 503, "暂时无法读取合集列表")
		return
	}
	rows.Close()
	// Also attach recordIds and item previews for admin visual editing.
	type collectionItemPreview struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		Model    string `json:"model"`
		FileHash string `json:"fileHash"`
	}
	type adminCollectionView struct {
		collectionView
		RecordIDs []string                `json:"recordIds"`
		Items     []collectionItemPreview `json:"items"`
	}
	out := make([]adminCollectionView, 0, len(items))
	for _, it := range items {
		recRows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind(
			"SELECT ci.record_id,COALESCE(r.name,''),COALESCE(r.kind,''),COALESCE(r.model,''),COALESCE(r.file_hash,'') "+
				"FROM texture_collection_items ci LEFT JOIN texture_records r ON r.record_id=ci.record_id "+
				"WHERE ci.collection_id=? ORDER BY ci.sort_order ASC,ci.added_at DESC"), it.ID)
		if err != nil {
			failure(w, 503, "暂时无法读取合集明细")
			return
		}
		rids := []string{}
		previews := []collectionItemPreview{}
		for recRows.Next() {
			var p collectionItemPreview
			if err := recRows.Scan(&p.ID, &p.Name, &p.Kind, &p.Model, &p.FileHash); err != nil {
				recRows.Close()
				failure(w, 503, "暂时无法读取合集明细")
				return
			}
			rids = append(rids, p.ID)
			previews = append(previews, p)
		}
		recRows.Close()
		out = append(out, adminCollectionView{collectionView: it, RecordIDs: rids, Items: previews})
	}
	respond(w, 200, map[string]any{"collections": out})
}

func (a *Server) adminAddCollectionItem(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !recordIDPattern.MatchString(id) {
		failure(w, 404, "合集不存在")
		return
	}
	var body struct {
		RecordID string `json:"recordId"`
	}
	if !decode(w, r, &body) {
		return
	}
	rid := strings.TrimSpace(body.RecordID)
	if !recordIDPattern.MatchString(rid) {
		failure(w, 400, "材质记录编号无效")
		return
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	var slug, coverID string
	err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT slug,cover_record_id FROM texture_collections WHERE collection_id=? FOR UPDATE"), id).Scan(&slug, &coverID)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "合集不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取合集")
		return
	}
	coverID = strings.TrimSpace(coverID)
	rids, status, msg := validateCollectionRecordIDs(tx, r, a.s.Bind, []string{rid})
	if status != 0 || len(rids) == 0 {
		if status == 0 {
			status, msg = 400, "材质记录编号无效"
		}
		failure(w, status, msg)
		return
	}
	var exists int
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT 1 FROM texture_collection_items WHERE collection_id=? AND record_id=?"), id, rids[0]).Scan(&exists)
	if err == nil {
		respond(w, 200, map[string]any{"collectionId": id, "recordId": rids[0], "alreadyPresent": true})
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		failure(w, 503, "暂时无法校验合集明细")
		return
	}
	var count int
	var maxSort int
	if err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*),COALESCE(MAX(sort_order),-1) FROM texture_collection_items WHERE collection_id=?"), id).Scan(&count, &maxSort); err != nil {
		failure(w, 503, "暂时无法校验合集容量")
		return
	}
	if count >= 100 {
		failure(w, 400, "单个合集最多包含 100 个材质")
		return
	}
	now := time.Now().Unix()
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO texture_collection_items(collection_id,record_id,sort_order,added_at) VALUES(?,?,?,?)"), id, rids[0], maxSort+1, now); err != nil {
		failure(w, 503, "暂时无法添加合集材质")
		return
	}
	nextCover := coverID
	if nextCover == "" {
		nextCover = rids[0]
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("UPDATE texture_collections SET cover_record_id=?,updated_at=? WHERE collection_id=?"), nextCover, now, id); err != nil {
		failure(w, 503, "暂时无法更新合集")
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "collection.update", "collection", id, store.AdminChange{Field: "addItem", Before: "", After: rids[0]}); err != nil {
		failure(w, 503, "暂时无法记录合集操作")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法保存合集材质")
		return
	}
	respond(w, 200, map[string]any{"collectionId": id, "recordId": rids[0], "alreadyPresent": false, "slug": slug})
}

func validateCollectionRecordIDs(tx *sql.Tx, r *http.Request, bind func(string) string, raw []string) ([]string, int, string) {
	if len(raw) > 100 {
		return nil, 400, "单个合集最多包含 100 个材质"
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		rid := strings.TrimSpace(item)
		if rid == "" || seen[rid] {
			continue
		}
		if !recordIDPattern.MatchString(rid) {
			return nil, 400, "材质记录编号无效"
		}
		var ok int
		err := tx.QueryRowContext(r.Context(), bind("SELECT 1 FROM texture_records r JOIN textures f ON f.hash=r.file_hash LEFT JOIN texture_metadata m ON m.record_id=r.record_id WHERE r.record_id=? AND r.deleted=FALSE AND f.deleted=FALSE AND r.is_public=TRUE AND "+approvedRecordSQL), rid).Scan(&ok)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 404, "合集中包含不存在、未公开或未通过审核的材质"
		}
		if err != nil {
			return nil, 503, "暂时无法校验合集材质"
		}
		seen[rid] = true
		out = append(out, rid)
	}
	return out, 0, ""
}

func (a *Server) adminCreateCollection(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	var body struct {
		Slug          string   `json:"slug"`
		Title         string   `json:"title"`
		Description   string   `json:"description"`
		CoverRecordID string   `json:"coverRecordId"`
		IsFeatured    bool     `json:"isFeatured"`
		SortOrder     int      `json:"sortOrder"`
		RecordIDs     []string `json:"recordIds"`
	}
	if !decode(w, r, &body) {
		return
	}
	slug := strings.ToLower(strings.TrimSpace(body.Slug))
	if !collectionSlugPattern.MatchString(slug) || len(slug) > 64 {
		failure(w, 400, "合集标识须为小写字母、数字或短横线（最多 64 字符）")
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" || !utf8.ValidString(title) || utf8.RuneCountInString(title) > 120 || strings.IndexFunc(title, unicode.IsControl) >= 0 {
		failure(w, 400, "合集标题须为 1–120 个字符")
		return
	}
	desc := strings.TrimSpace(body.Description)
	if !utf8.ValidString(desc) || utf8.RuneCountInString(desc) > 500 || strings.IndexFunc(desc, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) >= 0 {
		failure(w, 400, "合集简介不能超过 500 个字符")
		return
	}
	coverID := strings.TrimSpace(body.CoverRecordID)
	if coverID != "" && !recordIDPattern.MatchString(coverID) {
		failure(w, 400, "封面材质编号无效")
		return
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	rids, status, msg := validateCollectionRecordIDs(tx, r, a.s.Bind, body.RecordIDs)
	if status != 0 {
		failure(w, status, msg)
		return
	}
	if coverID != "" {
		var ok int
		err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT 1 FROM texture_records r JOIN textures f ON f.hash=r.file_hash LEFT JOIN texture_metadata m ON m.record_id=r.record_id WHERE r.record_id=? AND r.deleted=FALSE AND f.deleted=FALSE AND r.is_public=TRUE AND "+approvedRecordSQL), coverID).Scan(&ok)
		if errors.Is(err, sql.ErrNoRows) {
			failure(w, 404, "封面材质不存在、未公开或未通过审核")
			return
		}
		if err != nil {
			failure(w, 503, "暂时无法校验封面材质")
			return
		}
	} else if len(rids) > 0 {
		coverID = rids[0]
	}
	id, err := randomUUID()
	if err != nil {
		failure(w, 500, "无法创建合集")
		return
	}
	now := time.Now().Unix()
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO texture_collections(collection_id,slug,title,description,cover_record_id,created_by,is_featured,sort_order,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)"), id, slug, title, desc, coverID, u.ID, body.IsFeatured, body.SortOrder, now, now); err != nil {
		if uniqueViolation(err) {
			failure(w, 409, "该合集标识已存在")
		} else {
			failure(w, 503, "暂时无法创建合集")
		}
		return
	}
	for i, rid := range rids {
		if _, err := tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO texture_collection_items(collection_id,record_id,sort_order,added_at) VALUES(?,?,?,?)"), id, rid, i, now); err != nil {
			failure(w, 503, "暂时无法添加合集材质")
			return
		}
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "collection.create", "collection", id, store.AdminChange{Field: "slug", Before: "", After: slug}, store.AdminChange{Field: "title", Before: "", After: title}); err != nil {
		failure(w, 503, "暂时无法创建合集")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法创建合集")
		return
	}
	col, err := scanCollection(a.s.DB.QueryRowContext(r.Context(), a.s.Bind(collectionSelectSQL+" WHERE c.collection_id=?"), id))
	if err != nil {
		failure(w, 503, "暂时无法读取合集")
		return
	}
	respond(w, 201, col)
}

func (a *Server) adminUpdateCollection(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !recordIDPattern.MatchString(id) {
		failure(w, 404, "合集不存在")
		return
	}
	var body struct {
		Slug          *string   `json:"slug"`
		Title         *string   `json:"title"`
		Description   *string   `json:"description"`
		CoverRecordID *string   `json:"coverRecordId"`
		IsFeatured    *bool     `json:"isFeatured"`
		SortOrder     *int      `json:"sortOrder"`
		RecordIDs     *[]string `json:"recordIds"`
	}
	if !decode(w, r, &body) {
		return
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	var slug, title, desc, coverID string
	var featured bool
	var sortOrder int
	err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT slug,title,description,cover_record_id,is_featured,sort_order FROM texture_collections WHERE collection_id=? FOR UPDATE"), id).
		Scan(&slug, &title, &desc, &coverID, &featured, &sortOrder)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "合集不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取合集")
		return
	}
	coverID = strings.TrimSpace(coverID)
	oldTitle := title
	if body.Slug != nil {
		next := strings.ToLower(strings.TrimSpace(*body.Slug))
		if !collectionSlugPattern.MatchString(next) || len(next) > 64 {
			failure(w, 400, "合集标识须为小写字母、数字或短横线（最多 64 字符）")
			return
		}
		slug = next
	}
	if body.Title != nil {
		next := strings.TrimSpace(*body.Title)
		if next == "" || !utf8.ValidString(next) || utf8.RuneCountInString(next) > 120 || strings.IndexFunc(next, unicode.IsControl) >= 0 {
			failure(w, 400, "合集标题须为 1–120 个字符")
			return
		}
		title = next
	}
	if body.Description != nil {
		next := strings.TrimSpace(*body.Description)
		if !utf8.ValidString(next) || utf8.RuneCountInString(next) > 500 || strings.IndexFunc(next, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) >= 0 {
			failure(w, 400, "合集简介不能超过 500 个字符")
			return
		}
		desc = next
	}
	if body.CoverRecordID != nil {
		next := strings.TrimSpace(*body.CoverRecordID)
		if next != "" && !recordIDPattern.MatchString(next) {
			failure(w, 400, "封面材质编号无效")
			return
		}
		if next != "" {
			var ok int
			if err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT 1 FROM texture_records r JOIN textures f ON f.hash=r.file_hash LEFT JOIN texture_metadata m ON m.record_id=r.record_id WHERE r.record_id=? AND r.deleted=FALSE AND f.deleted=FALSE AND r.is_public=TRUE AND "+approvedRecordSQL), next).Scan(&ok); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					failure(w, 404, "封面材质不存在、未公开或未通过审核")
				} else {
					failure(w, 503, "暂时无法校验封面材质")
				}
				return
			}
		}
		coverID = next
	}
	if body.IsFeatured != nil {
		featured = *body.IsFeatured
	}
	if body.SortOrder != nil {
		sortOrder = *body.SortOrder
	}
	now := time.Now().Unix()
	if body.RecordIDs != nil {
		rids, status, msg := validateCollectionRecordIDs(tx, r, a.s.Bind, *body.RecordIDs)
		if status != 0 {
			failure(w, status, msg)
			return
		}
		if _, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM texture_collection_items WHERE collection_id=?"), id); err != nil {
			failure(w, 503, "暂时无法更新合集材质")
			return
		}
		for i, rid := range rids {
			if _, err := tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO texture_collection_items(collection_id,record_id,sort_order,added_at) VALUES(?,?,?,?)"), id, rid, i, now); err != nil {
				failure(w, 503, "暂时无法更新合集材质")
				return
			}
		}
		if coverID == "" && len(rids) > 0 {
			coverID = rids[0]
		}
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("UPDATE texture_collections SET slug=?,title=?,description=?,cover_record_id=?,is_featured=?,sort_order=?,updated_at=? WHERE collection_id=?"), slug, title, desc, coverID, featured, sortOrder, now, id); err != nil {
		if uniqueViolation(err) {
			failure(w, 409, "该合集标识已存在")
		} else {
			failure(w, 503, "暂时无法更新合集")
		}
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "collection.update", "collection", id, store.AdminChange{Field: "title", Before: oldTitle, After: title}); err != nil {
		failure(w, 503, "暂时无法更新合集")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法更新合集")
		return
	}
	col, err := scanCollection(a.s.DB.QueryRowContext(r.Context(), a.s.Bind(collectionSelectSQL+" WHERE c.collection_id=?"), id))
	if err != nil {
		failure(w, 503, "暂时无法读取合集")
		return
	}
	respond(w, 200, col)
}

func (a *Server) adminDeleteCollection(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !recordIDPattern.MatchString(id) {
		failure(w, 404, "合集不存在")
		return
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	var slug string
	err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT slug FROM texture_collections WHERE collection_id=? FOR UPDATE"), id).Scan(&slug)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "合集不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法删除合集")
		return
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM texture_collections WHERE collection_id=?"), id); err != nil {
		failure(w, 503, "暂时无法删除合集")
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "collection.delete", "collection", id, store.AdminChange{Field: "slug", Before: slug, After: ""}); err != nil {
		failure(w, 503, "暂时无法删除合集")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法删除合集")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
