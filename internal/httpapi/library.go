package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type libraryRecord struct {
	textureRecord
	OwnerID         string `json:"ownerId"`
	OwnerName       string `json:"ownerName"`
	DisplayName     string `json:"displayName"`
	CollectionCount int64  `json:"collectionCount"`
	Collected       bool   `json:"collected"`
	LikeCount       int64  `json:"likeCount"`
	Liked           bool   `json:"liked"`
}

const libraryColumns = "r.record_id,r.file_hash,r.name,r.description,r.kind,r.model,r.is_public,r.owner_id,COALESCE(u.nickname,''),(SELECT COUNT(*) FROM wardrobe c WHERE c.record_id=r.record_id),(SELECT COUNT(*) FROM texture_likes l WHERE l.record_id=r.record_id),COALESCE(m.category,''),COALESCE(m.tags,'[]'),COALESCE(m.review_state,'approved'),COALESCE(m.review_reason,''),r.created_at"
const libraryTables = " FROM texture_records r JOIN textures f ON f.hash=r.file_hash LEFT JOIN users u ON u.id=r.owner_id LEFT JOIN texture_metadata m ON m.record_id=r.record_id"

func scanLibraryRecord(row interface{ Scan(...any) error }, item *libraryRecord, wardrobe bool) error {
	var owner sql.NullInt64
	var tags string
	fields := []any{&item.ID, &item.FileHash, &item.Name, &item.Description, &item.Kind, &item.Model, &item.Public, &owner, &item.OwnerName, &item.CollectionCount, &item.LikeCount, &item.Category, &tags, &item.ReviewState, &item.ReviewReason, &item.CreatedAt}
	if wardrobe {
		fields = append(fields, &item.DisplayName)
	}
	if err := row.Scan(fields...); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(tags), &item.Tags); err != nil {
		return err
	}
	if owner.Valid {
		item.OwnerID = strconv.FormatInt(owner.Int64, 10)
	}
	return nil
}

func (a *Server) publicLibrary(w http.ResponseWriter, r *http.Request) {
	where := " WHERE r.deleted=? AND f.deleted=? AND r.is_public=? AND " + approvedRecordSQL
	args := []any{false, false, true}
	if id := r.PathValue("id"); id != "" {
		if !recordIDPattern.MatchString(id) {
			failure(w, 404, "公开材质不存在")
			return
		}
		var item libraryRecord
		err := scanLibraryRecord(a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT "+libraryColumns+libraryTables+where+" AND r.record_id=?"), append(args, id)...), &item, false)
		if errors.Is(err, sql.ErrNoRows) {
			failure(w, 404, "公开材质不存在")
		} else if err != nil {
			failure(w, 503, "暂时无法读取公开材质")
		} else {
			if !a.libraryMembership(w, r, []*libraryRecord{&item}) {
				return
			}
			respond(w, 200, item)
		}
		return
	}
	q := r.URL.Query()
	page, size := 1, 24
	for _, field := range []struct {
		key   string
		value *int
		max   int
	}{{"page", &page, 1000000}, {"pageSize", &size, 60}} {
		if raw, exists := q[field.key]; exists {
			n, err := strconv.Atoi(raw[0])
			if err != nil || n < 1 || n > field.max {
				failure(w, 400, "分页参数无效")
				return
			}
			*field.value = n
		}
	}
	if kind := q.Get("kind"); kind != "" {
		if kind != "skin" && kind != "cape" {
			failure(w, 400, "材质类型无效")
			return
		}
		where += " AND r.kind=?"
		args = append(args, kind)
	}
	if owner := q.Get("owner"); owner != "" {
		id, err := strconv.ParseInt(owner, 10, 64)
		if err != nil || id < 1 {
			failure(w, 400, "上传者无效")
			return
		}
		where += " AND r.owner_id=?"
		args = append(args, id)
	}
	if name := strings.TrimSpace(q.Get("q")); name != "" {
		if utf8.RuneCountInString(name) > 255 {
			failure(w, 400, "搜索名称不能超过 255 个字符")
			return
		}
		// POSITION treats percent and underscore as literal characters on both databases.
		where += " AND POSITION(? IN r.name)>0"
		args = append(args, name)
	}
	if category := q.Get("category"); category != "" {
		where += " AND m.category=?"
		args = append(args, category)
	}
	if tag := q.Get("tag"); tag != "" {
		normalized, e := normalizeTextureTags([]string{tag})
		if e != nil || len(normalized) != 1 {
			failure(w, 400, "标签无效")
			return
		}
		raw, _ := json.Marshal(normalized[0])
		where += " AND POSITION(? IN m.tags)>0"
		args = append(args, string(raw))
	}
	if col := strings.ToLower(strings.TrimSpace(q.Get("collection"))); col != "" {
		if !collectionSlugPattern.MatchString(col) || len(col) > 64 {
			failure(w, 400, "合集标识无效")
			return
		}
		where += " AND EXISTS (SELECT 1 FROM texture_collection_items ci JOIN texture_collections tc ON tc.collection_id=ci.collection_id WHERE ci.record_id=r.record_id AND tc.slug=?)"
		args = append(args, col)
	}
	order := "r.name,r.record_id"
	var orderArgs []any
	switch q.Get("sort") {
	case "", "name":
	case "name-desc":
		order = "r.name DESC,r.record_id"
	case "collections":
		order = "(SELECT COUNT(*) FROM wardrobe c WHERE c.record_id=r.record_id) DESC,r.name,r.record_id"
	case "newest":
		order = "r.created_at DESC,r.record_id DESC"
	case "likes":
		order = "(SELECT COUNT(*) FROM texture_likes l WHERE l.record_id=r.record_id) DESC,(SELECT COUNT(*) FROM wardrobe c WHERE c.record_id=r.record_id) DESC,r.name,r.record_id"
	case "trending":
		cutoff := time.Now().Add(-30 * 24 * time.Hour).Unix()
		order = "((SELECT COUNT(*) FROM texture_likes l WHERE l.record_id=r.record_id AND l.created_at>=?)*4+(SELECT COUNT(*) FROM wardrobe c WHERE c.record_id=r.record_id AND c.collected_at>=?)*3+(SELECT COUNT(*) FROM texture_likes l WHERE l.record_id=r.record_id)*2+(SELECT COUNT(*) FROM wardrobe c WHERE c.record_id=r.record_id)) DESC,r.record_id DESC"
		orderArgs = []any{cutoff, cutoff}
	default:
		failure(w, 400, "排序方式无效")
		return
	}
	var total int64
	if err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*)"+libraryTables+where), args...).Scan(&total); err != nil {
		failure(w, 503, "暂时无法读取公开库")
		return
	}
	queryArgs := append(append([]any{}, args...), orderArgs...)
	queryArgs = append(queryArgs, size, (page-1)*size)
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind("SELECT "+libraryColumns+libraryTables+where+" ORDER BY "+order+" LIMIT ? OFFSET ?"), queryArgs...)
	if err != nil {
		failure(w, 503, "暂时无法读取公开库")
		return
	}
	defer rows.Close()
	items := []libraryRecord{}
	for rows.Next() {
		var item libraryRecord
		if err := scanLibraryRecord(rows, &item, false); err != nil {
			failure(w, 503, "暂时无法读取公开库")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		failure(w, 503, "暂时无法读取公开库")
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
	respond(w, 200, map[string]any{"textures": items, "total": total, "page": page, "pageSize": size})
}

func (a *Server) wardrobe(w http.ResponseWriter, r *http.Request) {
	u, _, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	where := " WHERE c.user_id=? AND r.deleted=? AND f.deleted=? AND " + approvedRecordSQL
	args := []any{u.ID, false, false}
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
		where += " AND (POSITION(? IN c.display_name)>0 OR POSITION(? IN r.name)>0)"
		args = append(args, query, query)
	}
	page, size, paginated, ok := texturePagination(w, r)
	if !ok {
		return
	}
	var total int64
	tables := libraryTables + " JOIN wardrobe c ON c.record_id=r.record_id"
	if paginated {
		if err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*)"+tables+where), args...).Scan(&total); err != nil {
			failure(w, 503, "暂时无法读取衣柜")
			return
		}
	}
	limit := ""
	if paginated {
		limit = " LIMIT ? OFFSET ?"
		args = append(args, size, (page-1)*size)
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind("SELECT "+libraryColumns+",c.display_name"+libraryTables+" JOIN wardrobe c ON c.record_id=r.record_id"+where+" ORDER BY c.display_name,r.record_id"+limit), args...)
	if err != nil {
		failure(w, 503, "暂时无法读取衣柜")
		return
	}
	defer rows.Close()
	items := []libraryRecord{}
	for rows.Next() {
		var item libraryRecord
		if err := scanLibraryRecord(rows, &item, true); err != nil {
			failure(w, 503, "暂时无法读取衣柜")
			return
		}
		item.Owned = item.OwnerID == strconv.FormatInt(u.ID, 10)
		items = append(items, item)
	}
	if rows.Err() != nil {
		failure(w, 503, "暂时无法读取衣柜")
		return
	}
	rows.Close()
	if !paginated {
		total = int64(len(items))
	}
	pointers := make([]*libraryRecord, len(items))
	for i := range items {
		items[i].Collected = true
		pointers[i] = &items[i]
	}
	if !a.populateUserLikes(w, r, u.ID, pointers) {
		return
	}
	respond(w, 200, map[string]any{"textures": items, "total": total, "page": page, "pageSize": size})
}

func (a *Server) manageWardrobe(w http.ResponseWriter, r *http.Request) {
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
		failure(w, 404, "材质记录不存在")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if r.Method == http.MethodPatch {
		if !decode(w, r, &body) {
			return
		}
		body.Name = strings.TrimSpace(body.Name)
		if body.Name == "" || utf8.RuneCountInString(body.Name) > 255 {
			failure(w, 400, "衣柜名称不能为空且不能超过 255 个字符")
			return
		}
	}
	tx, err := a.s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		failure(w, 503, "暂时无法修改衣柜")
		return
	}
	defer tx.Rollback()
	var owner sql.NullInt64
	var name string
	var public, removed, disabled bool
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT r.owner_id,r.name,r.is_public,(r.deleted OR NOT "+approvedRecordSQL+"),f.deleted FROM texture_records r JOIN textures f ON f.hash=r.file_hash WHERE r.record_id=? FOR UPDATE"), id).Scan(&owner, &name, &public, &removed, &disabled)
	if errors.Is(err, sql.ErrNoRows) && r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if errors.Is(err, sql.ErrNoRows) || (r.Method != http.MethodDelete && (removed || disabled)) {
		failure(w, 404, "材质记录不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取材质")
		return
	}
	var collected int
	if err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM wardrobe WHERE user_id=? AND record_id=?"), u.ID, id).Scan(&collected); err != nil {
		failure(w, 503, "暂时无法读取衣柜")
		return
	}
	switch r.Method {
	case http.MethodPut:
		if !public && (!owner.Valid || owner.Int64 != u.ID) && collected == 0 {
			failure(w, 404, "找不到可收藏的材质")
			return
		}
		if collected == 0 {
			_, err = tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO wardrobe(user_id,record_id,display_name,collected_at) VALUES(?,?,?,?)"), u.ID, id, name, time.Now().Unix())
		}
	case http.MethodPatch:
		if collected == 0 {
			failure(w, 404, "衣柜中没有这份材质")
			return
		}
		_, err = tx.ExecContext(r.Context(), a.s.Bind("UPDATE wardrobe SET display_name=? WHERE user_id=? AND record_id=?"), body.Name, u.ID, id)
	case http.MethodDelete:
		_, err = tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM wardrobe WHERE user_id=? AND record_id=?"), u.ID, id)
	}
	if err != nil {
		failure(w, 503, "暂时无法修改衣柜")
		return
	}
	if tx.Commit() != nil {
		failure(w, 503, "暂时无法修改衣柜")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Unpaginated responses remain available for existing API clients.
func texturePagination(w http.ResponseWriter, r *http.Request) (int, int, bool, bool) {
	_, hasPage := r.URL.Query()["page"]
	_, hasSize := r.URL.Query()["pageSize"]
	if !hasPage && !hasSize {
		return 1, 0, false, true
	}
	page, size, ok := adminPagination(w, r)
	return page, size, true, ok
}

func (a *Server) libraryMembership(w http.ResponseWriter, r *http.Request, items []*libraryRecord) bool {
	if len(items) == 0 {
		return true
	}
	if _, err := r.Cookie("ws_session"); err != nil {
		return true
	}
	u, _, err := a.current(r)
	if errors.Is(err, errCredentials) || errors.Is(err, sql.ErrNoRows) {
		return true
	}
	if err != nil {
		sessionError(w, err)
		return false
	}
	args := []any{u.ID}
	marks := make([]string, len(items))
	for i, item := range items {
		marks[i] = "?"
		args = append(args, item.ID)
		item.Owned = item.OwnerID == strconv.FormatInt(u.ID, 10)
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind("SELECT record_id FROM wardrobe WHERE user_id=? AND record_id IN ("+strings.Join(marks, ",")+")"), args...)
	if err != nil {
		failure(w, 503, "暂时无法读取衣柜")
		return false
	}
	defer rows.Close()
	collected := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			failure(w, 503, "暂时无法读取衣柜")
			return false
		}
		collected[id] = true
	}
	if rows.Err() != nil {
		failure(w, 503, "暂时无法读取衣柜")
		return false
	}
	rows.Close()
	for _, item := range items {
		item.Collected = collected[item.ID]
	}
	return a.populateUserLikes(w, r, u.ID, items)
}

func (a *Server) populateUserLikes(w http.ResponseWriter, r *http.Request, userID int64, items []*libraryRecord) bool {
	if len(items) == 0 {
		return true
	}
	args := []any{userID}
	marks := make([]string, len(items))
	for i, item := range items {
		marks[i] = "?"
		args = append(args, item.ID)
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind("SELECT record_id FROM texture_likes WHERE user_id=? AND record_id IN ("+strings.Join(marks, ",")+")"), args...)
	if err != nil {
		failure(w, 503, "暂时无法读取点赞状态")
		return false
	}
	defer rows.Close()
	liked := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			failure(w, 503, "暂时无法读取点赞状态")
			return false
		}
		liked[id] = true
	}
	if rows.Err() != nil {
		failure(w, 503, "暂时无法读取点赞状态")
		return false
	}
	for _, item := range items {
		item.Liked = liked[item.ID]
	}
	return true
}

func (a *Server) manageTextureLike(w http.ResponseWriter, r *http.Request) {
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
		failure(w, 404, "材质记录不存在")
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		failure(w, 503, "暂时无法更新点赞状态")
		return
	}
	defer tx.Rollback()
	var owner sql.NullInt64
	var public, removed, disabled bool
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT r.owner_id,r.is_public,(r.deleted OR NOT "+approvedRecordSQL+"),f.deleted FROM texture_records r JOIN textures f ON f.hash=r.file_hash WHERE r.record_id=? FOR UPDATE"), id).Scan(&owner, &public, &removed, &disabled)
	if errors.Is(err, sql.ErrNoRows) && r.Method == http.MethodDelete {
		respond(w, 200, map[string]any{"liked": false, "likeCount": 0})
		return
	}
	if errors.Is(err, sql.ErrNoRows) || (r.Method != http.MethodDelete && (removed || disabled)) {
		failure(w, 404, "材质记录不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取材质")
		return
	}
	liked := false
	switch r.Method {
	case http.MethodPut:
		if !public && (!owner.Valid || owner.Int64 != u.ID) {
			failure(w, 404, "材质记录不存在")
			return
		}
		var exists int
		if err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM texture_likes WHERE user_id=? AND record_id=?"), u.ID, id).Scan(&exists); err != nil {
			failure(w, 503, "暂时无法更新点赞状态")
			return
		}
		if exists == 0 {
			_, err = tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO texture_likes(user_id,record_id,created_at) VALUES(?,?,?)"), u.ID, id, time.Now().Unix())
		}
		liked = true
	case http.MethodDelete:
		_, err = tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM texture_likes WHERE user_id=? AND record_id=?"), u.ID, id)
		liked = false
	}
	if err != nil {
		failure(w, 503, "暂时无法更新点赞状态")
		return
	}
	var count int64
	if err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM texture_likes WHERE record_id=?"), id).Scan(&count); err != nil {
		failure(w, 503, "暂时无法更新点赞状态")
		return
	}
	if tx.Commit() != nil {
		failure(w, 503, "暂时无法更新点赞状态")
		return
	}
	respond(w, 200, map[string]any{"liked": liked, "likeCount": count})
}
