package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestV050RoutesAndLocalizedCopy(t *testing.T) {
	for _, path := range []string{
		"/collections",
		"/collections/winter-2026",
		"/creators/12345",
	} {
		if !isSPAPath(path) {
			t.Fatalf("expected SPA route %q to be valid", path)
		}
	}
	for _, bad := range []string{
		"/creators/notanumber",
		"/collections/Bad_Slug",
		"/collections/" + strings.Repeat("a", 65),
	} {
		if isSPAPath(bad) {
			t.Fatalf("expected invalid route %q to be rejected", bad)
		}
	}

	adv := advancedAppearance{
		LocalizedCopy: map[string]map[string]string{
			"zh-CN": {"首页": "首页"},
			"zh-TW": {"首页": "首頁"},
			"en":    {"首页": "Home"},
		},
	}
	if err := adv.validate(); err != nil {
		t.Fatalf("expected zh-TW copy to validate, got %v", err)
	}
	badAdv := advancedAppearance{LocalizedCopy: map[string]map[string]string{"jp": {"a": "b"}}}
	if err := badAdv.validate(); err == nil {
		t.Fatal("expected unsupported locale to be rejected")
	}

	req := httptest.NewRequest("GET", "/api/admin/events?from=100&to=200&action=user.ban&actorId=3&targetType=user&q=hello", nil)
	w := httptest.NewRecorder()
	where, args, ok := adminEventFilter(w, req)
	if !ok || !strings.Contains(where, "created_at>=?") || !strings.Contains(where, "created_at<=?") || !strings.Contains(where, "action=?") || !strings.Contains(where, "actor_id=?") || !strings.Contains(where, "target_type=?") || len(args) < 6 {
		t.Fatalf("unexpected filter: ok=%v where=%q args=%v", ok, where, args)
	}
}

func TestV050FeaturesBothDatabases(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newManagementApp(t, dialect)
			now := time.Now().Unix()

			// Seed approved public skin & cape owned by user 1.
			skinBytes := makeTestSkinPNG(t)
			recResp := f.raw(1, "POST", "/api/mojang/import", "application/json", []byte(`{"username":"bad name!","importSkin":true}`))
			if recResp.Code != 400 {
				t.Fatalf("expected 400 for invalid username, got %d", recResp.Code)
			}
			skinHashSum := sha256.Sum256(skinBytes)
			skinHash := hex.EncodeToString(skinHashSum[:])
			f.exec("INSERT INTO textures(hash,name,kind,model,is_public,deleted) VALUES(?,?,?,?,?,?)", skinHash, "testskin", "skin", "slim", true, false)
			if _, err := saveTexture(f.app.cfg.TextureDir, skinHash, skinBytes); err != nil {
				t.Fatal(err)
			}
			skinRecID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			capeRecID := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			f.exec("INSERT INTO texture_records(record_id,file_hash,owner_id,name,description,kind,model,is_public,deleted,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)", skinRecID, skinHash, 1, "Hero Skin", "", "skin", "slim", true, false, now)
			f.exec("INSERT INTO texture_records(record_id,file_hash,owner_id,name,description,kind,model,is_public,deleted,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)", capeRecID, skinHash, 1, "Hero Cape", "", "cape", "default", true, false, now)
			f.exec("INSERT INTO texture_metadata(record_id,category,tags,review_state,review_reason) VALUES(?,?,?,?,?)", skinRecID, "", "[]", "approved", "")
			f.exec("INSERT INTO texture_metadata(record_id,category,tags,review_state,review_reason) VALUES(?,?,?,?,?)", capeRecID, "", "[]", "pending", "")

			// Create character for user 1.
			charResp := f.raw(1, "POST", "/api/characters", "application/json", []byte(`{"name":"OutfitHero"}`))
			if charResp.Code != 201 {
				t.Fatalf("create char: %d %s", charResp.Code, charResp.Body.String())
			}
			var ch Character
			_ = json.Unmarshal(charResp.Body.Bytes(), &ch)

			// Outfit create & apply (skin only, approved).
			outfitBody, _ := json.Marshal(map[string]any{"name": "Daily Look", "skinRecordId": skinRecID, "skinModel": "default"})
			oResp := f.raw(1, "POST", "/api/outfits", "application/json", outfitBody)
			if oResp.Code != 201 {
				t.Fatalf("create outfit: %d %s", oResp.Code, oResp.Body.String())
			}
			var outfit outfitView
			_ = json.Unmarshal(oResp.Body.Bytes(), &outfit)
			applyBody, _ := json.Marshal(map[string]any{"characterId": ch.ID})
			aResp := f.raw(1, "POST", "/api/outfits/"+outfit.ID+"/apply", "application/json", applyBody)
			if aResp.Code != 200 {
				t.Fatalf("apply outfit: %d %s", aResp.Code, aResp.Body.String())
			}
			var updated Character
			_ = json.Unmarshal(aResp.Body.Bytes(), &updated)
			if updated.SkinHash != skinHash || updated.Model != "default" {
				t.Fatalf("unexpected applied character: %+v", updated)
			}

			// Creator profile must NOT leak email and must expose working /api/avatars/<id>.png URL.
			creatorResp := f.raw(0, "GET", "/api/creators/1", "", nil)
			if creatorResp.Code != 200 {
				t.Fatalf("creator profile: %d %s", creatorResp.Code, creatorResp.Body.String())
			}
			if strings.Contains(creatorResp.Body.String(), "1@example.test") || strings.Contains(creatorResp.Body.String(), "email") {
				t.Fatalf("creator profile leaked email: %s", creatorResp.Body.String())
			}
			var creatorProfile creatorProfileView
			if err := json.Unmarshal(creatorResp.Body.Bytes(), &creatorProfile); err != nil {
				t.Fatalf("decode creator profile: %v", err)
			}
			if creatorProfile.AvatarURL != "/api/avatars/1.png" {
				t.Fatalf("expected /api/avatars/1.png, got %q", creatorProfile.AvatarURL)
			}
			avatarResp := f.raw(0, "GET", creatorProfile.AvatarURL, "", nil)
			if avatarResp.Code != 200 || !strings.HasPrefix(avatarResp.Header().Get("Content-Type"), "image/png") {
				t.Fatalf("creator avatar fetch failed: code=%d ct=%q", avatarResp.Code, avatarResp.Header().Get("Content-Type"))
			}

			// Bulk review cape -> approved.
			brResp := f.raw(3, "POST", "/api/admin/review/bulk", "application/json", []byte(`{"ids":["`+capeRecID+`"],"state":"approved","reason":"looks good"}`))
			if brResp.Code != 200 {
				t.Fatalf("bulk review: %d %s", brResp.Code, brResp.Body.String())
			}

			// Admin collection create & public read.
			colResp := f.raw(3, "POST", "/api/admin/collections", "application/json", []byte(`{"slug":"staff-picks","title":"Staff Picks","isFeatured":true,"recordIds":["`+skinRecID+`","`+capeRecID+`"]}`))
			if colResp.Code != 201 {
				t.Fatalf("create collection: %d %s", colResp.Code, colResp.Body.String())
			}
			pubColResp := f.raw(0, "GET", "/api/collections/staff-picks", "", nil)
			if pubColResp.Code != 200 || !strings.Contains(pubColResp.Body.String(), skinRecID) {
				t.Fatalf("public collection: %d %s", pubColResp.Code, pubColResp.Body.String())
			}

			// Bulk admin user points & notify.
			bpResp := f.raw(3, "POST", "/api/admin/users/bulk", "application/json", []byte(`{"userIds":[1,2],"action":"adjust_points","delta":25,"reason":"event"}`))
			if bpResp.Code != 200 {
				t.Fatalf("bulk points: %d %s", bpResp.Code, bpResp.Body.String())
			}
			bnResp := f.raw(3, "POST", "/api/admin/users/bulk", "application/json", []byte(`{"userIds":[1],"action":"notify","title":"Hi","body":"Welcome!","link":"/collections"}`))
			if bnResp.Code != 200 {
				t.Fatalf("bulk notify: %d %s", bnResp.Code, bnResp.Body.String())
			}

			// Admin trends.
			trResp := f.raw(3, "GET", "/api/admin/trends?days=7", "", nil)
			if trResp.Code != 200 || !strings.Contains(trResp.Body.String(), `"pointsEarned":50`) {
				t.Fatalf("admin trends: %d %s", trResp.Code, trResp.Body.String())
			}

			// Admin users filter.
			uResp := f.raw(3, "GET", "/api/admin/users?role=admin&status=active", "", nil)
			if uResp.Code != 200 || !strings.Contains(uResp.Body.String(), `"id":"3"`) {
				t.Fatalf("admin users filter: %d %s", uResp.Code, uResp.Body.String())
			}

			// Compliance JSON export with sha256.
			expResp := f.raw(3, "GET", "/api/admin/events/export?format=json&action=collection.create", "", nil)
			if expResp.Code != 200 {
				t.Fatalf("json export: %d %s", expResp.Code, expResp.Body.String())
			}
			var exported struct {
				FormatVersion int          `json:"formatVersion"`
				SHA256        string       `json:"sha256"`
				Events        []adminEvent `json:"events"`
			}
			if err := json.NewDecoder(bytes.NewReader(expResp.Body.Bytes())).Decode(&exported); err != nil {
				t.Fatal(err)
			}
			rawEvents, _ := json.Marshal(exported.Events)
			wantSum := sha256.Sum256(rawEvents)
			if exported.FormatVersion != 1 || exported.SHA256 != hex.EncodeToString(wantSum[:]) || len(exported.Events) != 1 {
				t.Fatalf("invalid audit json export: %+v", exported)
			}
		})
	}
}

func TestV050OutfitsCollectionsAndCreatorStatsBothDatabases(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newManagementApp(t, dialect)
			now := time.Now().Unix()

			skinBytes := makeTestSkinPNG(t)
			capeBytes := makeTestCapePNG(t)
			skinHashSum := sha256.Sum256(skinBytes)
			capeHashSum := sha256.Sum256(capeBytes)
			skinHash := hex.EncodeToString(skinHashSum[:])
			capeHash := hex.EncodeToString(capeHashSum[:])
			f.exec("INSERT INTO textures(hash,name,kind,model,is_public,deleted) VALUES(?,?,?,?,?,?)", skinHash, "solo-skin", "skin", "slim", true, false)
			f.exec("INSERT INTO textures(hash,name,kind,model,is_public,deleted) VALUES(?,?,?,?,?,?)", capeHash, "solo-cape", "cape", "default", true, false)

			skinRecID := "11111111111111111111111111111111"
			capeRecID := "22222222222222222222222222222222"
			f.exec("INSERT INTO texture_records(record_id,file_hash,owner_id,name,description,kind,model,is_public,deleted,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)", skinRecID, skinHash, 1, "Solo Skin", "", "skin", "slim", true, false, now)
			f.exec("INSERT INTO texture_records(record_id,file_hash,owner_id,name,description,kind,model,is_public,deleted,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)", capeRecID, capeHash, 1, "Solo Cape", "", "cape", "default", true, false, now)
			f.exec("INSERT INTO texture_metadata(record_id,category,tags,review_state,review_reason) VALUES(?,?,?,?,?)", skinRecID, "", "[]", "approved", "")
			f.exec("INSERT INTO texture_metadata(record_id,category,tags,review_state,review_reason) VALUES(?,?,?,?,?)", capeRecID, "", "[]", "approved", "")

			charResp := f.call(1, "POST", "/api/characters", map[string]any{"name": "SoloHero"})
			webStatus(t, charResp, 201)
			var ch Character
			_ = json.Unmarshal(charResp.Body.Bytes(), &ch)

			// 1. Skin-only outfit + Cape-only outfit (no CHAR(32) space padding on PostgreSQL).
			skinOutfitResp := f.call(1, "POST", "/api/outfits", map[string]any{
				"name":         "Skin Only",
				"skinRecordId": skinRecID,
				"skinModel":    "slim",
			})
			webStatus(t, skinOutfitResp, 201)
			var skinOutfit outfitView
			_ = json.Unmarshal(skinOutfitResp.Body.Bytes(), &skinOutfit)

			capeOutfitResp := f.call(1, "POST", "/api/outfits", map[string]any{
				"name":         "Cape Only",
				"capeRecordId": capeRecID,
			})
			webStatus(t, capeOutfitResp, 201)
			var capeOutfit outfitView
			_ = json.Unmarshal(capeOutfitResp.Body.Bytes(), &capeOutfit)

			listOutfitsResp := f.call(1, "GET", "/api/outfits", nil)
			webStatus(t, listOutfitsResp, 200)
			var listed struct {
				Outfits []outfitView `json:"outfits"`
			}
			if err := json.Unmarshal(listOutfitsResp.Body.Bytes(), &listed); err != nil || len(listed.Outfits) != 2 {
				t.Fatalf("unexpected outfits list: %s err=%v", listOutfitsResp.Body.String(), err)
			}
			for _, o := range listed.Outfits {
				switch o.ID {
				case skinOutfit.ID:
					if o.SkinRecordID != skinRecID || o.CapeRecordID != "" || !o.SkinAvailable || o.CapeAvailable {
						t.Fatalf("skin-only outfit corrupted: %+v", o)
					}
				case capeOutfit.ID:
					if o.SkinRecordID != "" || o.SkinModel != "" || o.CapeRecordID != capeRecID || o.SkinAvailable || !o.CapeAvailable {
						t.Fatalf("cape-only outfit corrupted: %+v", o)
					}
				}
			}

			// Update & apply both outfits.
			updSkin := f.call(1, "PATCH", "/api/outfits/"+skinOutfit.ID, map[string]any{"name": "Skin Only v2"})
			webStatus(t, updSkin, 200)
			updCape := f.call(1, "PATCH", "/api/outfits/"+capeOutfit.ID, map[string]any{"name": "Cape Only v2"})
			webStatus(t, updCape, 200)

			applySkin := f.call(1, "POST", "/api/outfits/"+skinOutfit.ID+"/apply", map[string]any{"characterId": ch.ID})
			webStatus(t, applySkin, 200)
			applyCape := f.call(1, "POST", "/api/outfits/"+capeOutfit.ID+"/apply", map[string]any{"characterId": ch.ID})
			webStatus(t, applyCape, 200)
			var afterApply Character
			_ = json.Unmarshal(applyCape.Body.Bytes(), &afterApply)
			if afterApply.SkinHash != skinHash || afterApply.CapeHash != capeHash || afterApply.Model != "slim" {
				t.Fatalf("unexpected character after skin+cape solo outfits: %+v", afterApply)
			}

			// 2. Creator stats (totalLikes & totalCollections) on both MySQL and PostgreSQL.
			f.exec("INSERT INTO texture_likes(user_id,record_id,created_at) VALUES(?,?,?)", 2, skinRecID, now)
			f.exec("INSERT INTO texture_likes(user_id,record_id,created_at) VALUES(?,?,?)", 3, skinRecID, now)
			f.exec("INSERT INTO texture_likes(user_id,record_id,created_at) VALUES(?,?,?)", 2, capeRecID, now)
			f.exec("INSERT INTO wardrobe(user_id,record_id,display_name,collected_at) VALUES(?,?,?,?)", 2, skinRecID, "Creator Skin", now)
			f.exec("INSERT INTO wardrobe(user_id,record_id,display_name,collected_at) VALUES(?,?,?,?)", 3, capeRecID, "Creator Cape", now)

			creatorResp := f.call(0, "GET", "/api/creators/1", nil)
			webStatus(t, creatorResp, 200)
			var cp creatorProfileView
			if err := json.Unmarshal(creatorResp.Body.Bytes(), &cp); err != nil {
				t.Fatal(err)
			}
			if cp.PublicTextureCount != 2 || cp.TotalLikes != 3 || cp.TotalCollections != 2 {
				t.Fatalf("unexpected creator stats: %+v", cp)
			}

			// 3. Empty collection -> first add item sets cover automatically; CREATE & PATCH return accurate itemCount & cover.
			emptyColResp := f.call(3, "POST", "/api/admin/collections", map[string]any{
				"slug":       "empty-first-cover",
				"title":      "Empty Initially",
				"isFeatured": true,
			})
			webStatus(t, emptyColResp, 201)
			var emptyCol collectionView
			if err := json.Unmarshal(emptyColResp.Body.Bytes(), &emptyCol); err != nil {
				t.Fatal(err)
			}
			if emptyCol.CoverRecordID != "" || emptyCol.CoverFileHash != "" || emptyCol.ItemCount != 0 {
				t.Fatalf("unexpected empty collection view: %+v", emptyCol)
			}
			webStatus(t, f.call(3, "POST", "/api/admin/collections/"+emptyCol.ID+"/items", map[string]string{"recordId": skinRecID}), 200)

			pubAfterAdd := f.call(0, "GET", "/api/collections/empty-first-cover", nil)
			webStatus(t, pubAfterAdd, 200)
			var pubDetail struct {
				Collection collectionView `json:"collection"`
			}
			_ = json.Unmarshal(pubAfterAdd.Body.Bytes(), &pubDetail)
			if pubDetail.Collection.CoverRecordID != skinRecID || pubDetail.Collection.CoverFileHash != skinHash || pubDetail.Collection.CoverKind != "skin" || pubDetail.Collection.CoverModel != "slim" || pubDetail.Collection.ItemCount != 1 {
				t.Fatalf("expected auto-assigned cover after first item add, got %+v", pubDetail.Collection)
			}

			// PATCH collection returns accurate itemCount and cover fields.
			patchCol := f.call(3, "PATCH", "/api/admin/collections/"+emptyCol.ID, map[string]any{
				"title":     "Updated Title",
				"recordIds": []string{skinRecID, capeRecID},
			})
			webStatus(t, patchCol, 200)
			var patchedCol collectionView
			if err := json.Unmarshal(patchCol.Body.Bytes(), &patchedCol); err != nil {
				t.Fatal(err)
			}
			if patchedCol.Title != "Updated Title" || patchedCol.ItemCount != 2 || patchedCol.CoverFileHash != skinHash || patchedCol.CoverKind != "skin" || patchedCol.CoverModel != "slim" {
				t.Fatalf("PATCH collection returned stale/incomplete view: %+v", patchedCol)
			}

			// 4. Cover visibility: pending review hides coverFileHash/kind/model; deleting underlying texture file also hides them.
			f.exec("UPDATE texture_metadata SET review_state='pending' WHERE record_id=?", skinRecID)
			pubPendingCover := f.call(0, "GET", "/api/collections/empty-first-cover", nil)
			webStatus(t, pubPendingCover, 200)
			pubDetail = struct {
				Collection collectionView `json:"collection"`
			}{}
			_ = json.Unmarshal(pubPendingCover.Body.Bytes(), &pubDetail)
			if pubDetail.Collection.CoverFileHash != "" || pubDetail.Collection.CoverKind != "" || pubDetail.Collection.CoverModel != "" || pubDetail.Collection.ItemCount != 1 {
				t.Fatalf("pending cover leaked or wrong itemCount: %+v", pubDetail.Collection)
			}

			// Approve skin again, then mark underlying textures row deleted=TRUE.
			f.exec("UPDATE texture_metadata SET review_state='approved' WHERE record_id=?", skinRecID)
			f.exec("UPDATE textures SET deleted=TRUE WHERE hash=?", skinHash)
			pubDeletedCover := f.call(0, "GET", "/api/collections/empty-first-cover", nil)
			webStatus(t, pubDeletedCover, 200)
			pubDetail = struct {
				Collection collectionView `json:"collection"`
			}{}
			_ = json.Unmarshal(pubDeletedCover.Body.Bytes(), &pubDetail)
			if pubDetail.Collection.CoverFileHash != "" || pubDetail.Collection.CoverKind != "" || pubDetail.Collection.CoverModel != "" || pubDetail.Collection.ItemCount != 1 {
				t.Fatalf("deleted texture file cover leaked or wrong itemCount: %+v", pubDetail.Collection)
			}
		})
	}
}
