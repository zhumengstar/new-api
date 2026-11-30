package model

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const UserNameMaxLength = 20

var userSortColumns = map[string]string{
	"id":                   "id",
	"username":             "username",
	"quota":                "quota",
	"group":                "group",
	"created_at":           "created_at",
	"last_login_at":        "last_login_at",
	"total_consumed_quota": "used_quota",
	"today_consumed_quota": "today_consumed_quota",
}

type UserSortOptions struct {
	SortBy    string
	SortOrder string
}

func NewUserSortOptions(sortBy string, sortOrder string) UserSortOptions {
	normalizedSortBy := strings.ToLower(strings.TrimSpace(sortBy))
	normalizedSortOrder := strings.ToLower(strings.TrimSpace(sortOrder))
	if _, ok := userSortColumns[normalizedSortBy]; !ok {
		normalizedSortBy = "id"
		normalizedSortOrder = "desc"
	} else if normalizedSortOrder != "asc" {
		normalizedSortOrder = "desc"
	}

	return UserSortOptions{
		SortBy:    normalizedSortBy,
		SortOrder: normalizedSortOrder,
	}
}

func (options UserSortOptions) Apply(query *gorm.DB) *gorm.DB {
	columnName, ok := userSortColumns[options.SortBy]
	if !ok || options.SortBy == "today_consumed_quota" {
		columnName = "id"
	}
	q := query.Order(clause.OrderByColumn{
		Column: clause.Column{Name: columnName},
		Desc:   options.SortOrder != "asc",
	})
	if columnName != "id" {
		q = q.Order(clause.OrderByColumn{
			Column: clause.Column{Name: "id"},
			Desc:   true,
		})
	}
	return q
}

func resolveUserSortOptions(sortOptions []UserSortOptions) UserSortOptions {
	if len(sortOptions) == 0 {
		return NewUserSortOptions("", "")
	}
	return sortOptions[0]
}

// User if you add sensitive fields, don't forget to clean them in setupLogin function.
// Otherwise, the sensitive information will be saved on local storage in plain text!
type User struct {
	Id                   int                        `json:"id"`
	Username             string                     `json:"username" gorm:"unique;index" validate:"max=20"`
	Password             string                     `json:"password" gorm:"not null;" validate:"min=8,max=128"`
	HasPassword          bool                       `json:"-" gorm:"-:all"`
	OriginalPassword     string                     `json:"original_password" gorm:"-:all"` // this field is only for Password change verification, don't save it to database!
	DisplayName          string                     `json:"display_name" gorm:"index" validate:"max=20"`
	Role                 int                        `json:"role" gorm:"type:int;default:1"`   // admin, common
	Status               int                        `json:"status" gorm:"type:int;default:1"` // enabled, disabled
	Email                string                     `json:"email" gorm:"index" validate:"max=50"`
	GitHubId             string                     `json:"github_id" gorm:"column:github_id;index"`
	DiscordId            string                     `json:"discord_id" gorm:"column:discord_id;index"`
	OidcId               string                     `json:"oidc_id" gorm:"column:oidc_id;index"`
	WeChatId             string                     `json:"wechat_id" gorm:"column:wechat_id;index"`
	TelegramId           string                     `json:"telegram_id" gorm:"column:telegram_id;index"`
	VerificationCode     string                     `json:"verification_code" gorm:"-:all"`                         // this field is only for Email verification, don't save it to database!
	AccessToken          *string                    `json:"-" gorm:"type:char(32);column:access_token;uniqueIndex"` // this token is for system management
	AccessTokenCreatedAt *int64                     `json:"-" gorm:"type:bigint;column:access_token_created_at"`
	Quota                int                        `json:"quota" gorm:"type:int;default:0"`
	UsedQuota            int                        `json:"used_quota" gorm:"type:int;default:0;column:used_quota"` // used quota
	RequestCount         int                        `json:"request_count" gorm:"type:int;default:0;"`               // request number
	Group                string                     `json:"group" gorm:"type:varchar(512);default:'default'"`
	AffCode              string                     `json:"aff_code" gorm:"type:varchar(32);column:aff_code;uniqueIndex"`
	AffCount             int                        `json:"aff_count" gorm:"type:int;default:0;column:aff_count"`
	AffQuota             int                        `json:"aff_quota" gorm:"type:int;default:0;column:aff_quota"`           // 邀请剩余额度
	AffHistoryQuota      int                        `json:"aff_history_quota" gorm:"type:int;default:0;column:aff_history"` // 邀请历史额度
	InviterId            int                        `json:"inviter_id" gorm:"type:int;column:inviter_id;index"`
	DeletedAt            gorm.DeletedAt             `gorm:"index"`
	LinuxDOId            string                     `json:"linux_do_id" gorm:"column:linux_do_id;index"`
	Setting              string                     `json:"setting" gorm:"type:text;column:setting"`
	Remark               string                     `json:"remark,omitempty" gorm:"type:varchar(255)" validate:"max=255"`
	StripeCustomer       string                     `json:"stripe_customer" gorm:"type:varchar(64);column:stripe_customer;index"`
	CreatedAt            int64                      `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	LastLoginAt          int64                      `json:"last_login_at" gorm:"default:0;column:last_login_at"`
	AuthVersion          int64                      `json:"-" gorm:"type:bigint;not null;default:1;column:auth_version"`
	RegisterIP           string                     `json:"register_ip,omitempty" gorm:"column:register_ip;type:varchar(64);index"`
	AdminPermissions     map[string]map[string]bool `json:"admin_permissions,omitempty" gorm:"-:all"`
	EffectiveGroupRatios map[string]float64         `json:"effective_group_ratios,omitempty" gorm:"-:all"`
	TodayConsumedQuota   int64                      `json:"today_consumed_quota" gorm:"-:all"`
	TotalConsumedQuota   int64                      `json:"total_consumed_quota" gorm:"-:all"`
	RPM                  int64                      `json:"rpm" gorm:"-:all"`
	MPM                  int64                      `json:"mpm" gorm:"-:all"`
}

func (user *User) ToBaseUser() *UserBase {
	cache := &UserBase{
		Id:          user.Id,
		Group:       user.Group,
		Quota:       user.Quota,
		Status:      user.Status,
		Role:        user.Role,
		Username:    user.Username,
		Setting:     user.Setting,
		Email:       user.Email,
		AuthVersion: user.AuthVersion,
		CacheSchema: userCacheSchemaVersion,
	}
	return cache
}

func (user *User) GetAccessToken() string {
	if user.AccessToken == nil {
		return ""
	}
	return *user.AccessToken
}

func (user *User) SetAccessToken(token string) {
	user.AccessToken = &token
}

// UpdateUserAccessToken rotates a dashboard personal access token without
// writing a stale user snapshot back over concurrently updated fields.
func UpdateUserAccessToken(id int, token string) error {
	if id == 0 {
		return errors.New("id 为空！")
	}
	result := DB.Model(&User{}).Where("id = ?", id).Updates(map[string]any{
		"access_token": token, "access_token_created_at": common.GetTimestamp(),
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// RevokeUserAccessToken returns the generation actually revoked under the row lock.
func RevokeUserAccessToken(id int) (string, error) {
	var tokenRef string
	err := DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).Select("id", "access_token").First(&user, id).Error; err != nil {
			return err
		}
		tokenRef = AccessTokenFingerprint(user.GetAccessToken())
		if tokenRef == "" {
			return nil
		}
		return tx.Model(&User{}).Where("id = ?", id).Updates(map[string]any{"access_token": nil, "access_token_created_at": nil}).Error
	})
	return tokenRef, err
}

func (user *User) GetSetting() dto.UserSetting {
	setting := dto.UserSetting{}
	if user.Setting != "" {
		err := common.Unmarshal([]byte(user.Setting), &setting)
		if err != nil {
			common.SysLog("failed to unmarshal setting: " + err.Error())
		}
	}
	return setting
}

func (user *User) SetSetting(setting dto.UserSetting) {
	settingBytes, err := common.Marshal(setting)
	if err != nil {
		common.SysLog("failed to marshal setting: " + err.Error())
		return
	}
	user.Setting = string(settingBytes)
}

func UpdateUserSetting(userId int, setting dto.UserSetting) error {
	if userId == 0 {
		return errors.New("id 为空！")
	}
	settingBytes, err := common.Marshal(setting)
	if err != nil {
		return err
	}
	settingValue := string(settingBytes)
	if err = DB.Model(&User{}).Where("id = ?", userId).Update("setting", settingValue).Error; err != nil {
		return err
	}
	return updateUserSettingCache(userId, settingValue)
}

// userBindColumns 允许通过 UpdateUserBindColumn 更新的第三方账号绑定列白名单。
// 列名只可能来自代码内部的 provider 实现，白名单是防御纵深，不依赖调用方自律。
var userBindColumns = map[string]bool{
	"github_id":   true,
	"discord_id":  true,
	"oidc_id":     true,
	"linux_do_id": true,
	"wechat_id":   true,
}

// UpdateUserBindColumn 第三方账号绑定字段的专用更新。
// 绑定操作必须只写绑定列：若改为“读取完整用户 → 改一个字段 → 整体更新”，
// 读快照期间并发发生的封禁、降权或分组变更会被旧快照覆盖恢复。
// 角色、状态、分组只允许通过各自带锁/CAS 的专用方法修改。
func UpdateUserBindColumn(userId int, column string, value string) error {
	if userId <= 0 {
		return errors.New("id 为空！")
	}
	if !userBindColumns[column] {
		return fmt.Errorf("invalid user bind column: %s", column)
	}
	return DB.Model(&User{}).Where("id = ?", userId).Update(column, value).Error
}

// 根据用户角色生成默认的边栏配置
func generateDefaultSidebarConfigForRole(userRole int) string {
	defaultConfig := map[string]any{}

	// 聊天区域 - 所有用户都可以访问
	defaultConfig["chat"] = map[string]any{
		"enabled":    true,
		"playground": true,
		"chat":       true,
	}

	// 控制台区域 - 所有用户都可以访问
	defaultConfig["console"] = map[string]any{
		"enabled":    true,
		"detail":     true,
		"token":      true,
		"log":        true,
		"midjourney": true,
		"task":       true,
	}

	// 个人中心区域 - 所有用户都可以访问
	defaultConfig["personal"] = map[string]any{
		"enabled":  true,
		"topup":    true,
		"personal": true,
	}

	// 管理员区域 - 根据角色决定
	if userRole == common.RoleAdminUser {
		// 管理员可以访问管理员区域，但不能访问系统设置
		defaultConfig["admin"] = map[string]any{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    false, // 管理员不能访问系统设置
		}
	} else if userRole == common.RoleRootUser {
		// 超级管理员可以访问所有功能
		defaultConfig["admin"] = map[string]any{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    true,
		}
	}
	// 普通用户不包含admin区域

	// 转换为JSON字符串
	configBytes, err := common.Marshal(defaultConfig)
	if err != nil {
		common.SysLog("生成默认边栏配置失败: " + err.Error())
		return ""
	}

	return string(configBytes)
}

// CheckUserExistOrDeleted check if user exist or deleted, if not exist, return false, nil, if deleted or exist, return true, nil
func CheckUserExistOrDeleted(username string, email string) (bool, error) {
	var user User

	// err := DB.Unscoped().First(&user, "username = ? or email = ?", username, email).Error
	// check email if empty
	var err error
	email = NormalizeEmail(email)
	if email == "" {
		err = DB.Unscoped().First(&user, "username = ?", username).Error
	} else {
		err = DB.Unscoped().First(&user, "username = ? or LOWER(email) = ?", username, email).Error
	}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// not exist, return false, nil
			return false, nil
		}
		// other error, return false, err
		return false, err
	}
	// exist, return true, nil
	return true, nil
}

func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func emailQuery(tx *gorm.DB, email string) *gorm.DB {
	if tx == nil {
		tx = DB
	}
	return tx.Unscoped().Model(&User{}).Where("LOWER(email) = ?", NormalizeEmail(email))
}

func CountUsersByEmail(email string) (int64, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return 0, nil
	}
	var count int64
	err := emailQuery(DB, email).Count(&count).Error
	return count, err
}

func IsEmailAvailable(email string, excludeUserID int) (bool, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return true, nil
	}
	query := emailQuery(DB, email)
	if excludeUserID > 0 {
		query = query.Where("id <> ?", excludeUserID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count == 0, nil
}

func EnsureEmailAvailable(email string, excludeUserID int) error {
	available, err := IsEmailAvailable(email, excludeUserID)
	if err != nil {
		return err
	}
	if !available {
		return ErrEmailAlreadyTaken
	}
	return nil
}

// withNormalizedEmailLock serializes concurrent writers that target the same
// normalized email inside tx, so a "check then write" sequence cannot be raced
// by two transactions. It must be called inside an active transaction; the lock
// is scoped to that transaction and released on commit/rollback.
//
//   - PostgreSQL: transaction-level advisory lock keyed by the normalized email.
//   - MySQL (default REPEATABLE READ): a locking read that takes a next-key/gap
//     lock on the email index, blocking concurrent inserts of the same value.
//   - SQLite: no explicit lock; the single-writer model already serializes the
//     write, so a racing second write fails instead of duplicating.
//
// An empty email is allowed to repeat and needs no serialization.
func withNormalizedEmailLock(tx *gorm.DB, email string, fn func(tx *gorm.DB) error) error {
	if err := lockNormalizedEmail(tx, email); err != nil {
		return err
	}
	return fn(tx)
}

func lockNormalizedEmail(tx *gorm.DB, email string) error {
	email = NormalizeEmail(email)
	if email == "" {
		return nil
	}
	switch {
	case common.UsingMainDatabase(common.DatabaseTypePostgreSQL):
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", email).Error; err != nil {
			return err
		}
	case common.UsingMainDatabase(common.DatabaseTypeMySQL):
		var ids []int
		if err := tx.Raw("SELECT id FROM users WHERE email = ? FOR UPDATE", email).Scan(&ids).Error; err != nil {
			return err
		}
	}
	return nil
}

func GetMaxUserId() int {
	var user User
	DB.Unscoped().Last(&user)
	return user.Id
}

type userTodayQuotaCacheEntry struct {
	lastUpdate    time.Time
	dayStart      int64
	quotaMap      map[int]int64
	sortedUserIDs []int
}

var (
	userTodayQuotaCacheLock sync.RWMutex
	userTodayQuotaCache     userTodayQuotaCacheEntry
)

func ShanghaiTodayStartUnix() int64 {
	location := time.FixedZone("Asia/Shanghai", 8*60*60)
	now := time.Now().In(location)
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location).Unix()
}

// ShanghaiUserLogMinStartUnix 返回普通用户可查询的日志最早时间戳（保留今昨两天的数据日志）
func ShanghaiUserLogMinStartUnix() int64 {
	return ShanghaiTodayStartUnix() - 86400
}

func shanghaiTodayStartUnix() int64 {
	return ShanghaiTodayStartUnix()
}

func getTodayUserConsumptionMap() (map[int]int64, []int, error) {
	todayStart := ShanghaiTodayStartUnix()
	userTodayQuotaCacheLock.RLock()
	if time.Since(userTodayQuotaCache.lastUpdate) < 15*time.Second && userTodayQuotaCache.dayStart == todayStart && userTodayQuotaCache.quotaMap != nil {
		m := userTodayQuotaCache.quotaMap
		ids := userTodayQuotaCache.sortedUserIDs
		userTodayQuotaCacheLock.RUnlock()
		return m, ids, nil
	}
	userTodayQuotaCacheLock.RUnlock()

	userTodayQuotaCacheLock.Lock()
	defer userTodayQuotaCacheLock.Unlock()

	if time.Since(userTodayQuotaCache.lastUpdate) < 15*time.Second && userTodayQuotaCache.dayStart == todayStart && userTodayQuotaCache.quotaMap != nil {
		return userTodayQuotaCache.quotaMap, userTodayQuotaCache.sortedUserIDs, nil
	}

	var quotaDB *gorm.DB = LOG_DB
	if quotaDB == nil {
		quotaDB = DB
	}

	type userQuotaRow struct {
		UserID int   `gorm:"column:user_id"`
		Quota  int64 `gorm:"column:today_quota"`
	}
	var rows []userQuotaRow
	var err error
	if DB != nil {
		err = DB.Table("quota_data").
			Select("user_id, COALESCE(SUM(quota), 0) AS today_quota").
			Where("created_at >= ? AND user_id > 0", todayStart).
			Group("user_id").
			Having("SUM(quota) > 0").
			Order("today_quota DESC").
			Scan(&rows).Error
	}
	if (err != nil || len(rows) == 0) && quotaDB != nil {
		err = quotaDB.Table("logs").
			Select("user_id, COALESCE(SUM(quota), 0) AS today_quota").
			Where("type = ? AND created_at >= ?", LogTypeConsume, todayStart).
			Group("user_id").
			Having("SUM(quota) > 0").
			Order("today_quota DESC").
			Scan(&rows).Error
		if err != nil {
			return nil, nil, err
		}
	}

	quotaMap := make(map[int]int64, len(rows)+16)
	for _, row := range rows {
		if row.UserID > 0 && row.Quota > 0 {
			quotaMap[row.UserID] += row.Quota
		}
	}
	CacheQuotaDataLock.Lock()
	for _, item := range CacheQuotaData {
		if item != nil && item.CreatedAt >= todayStart && item.UserID > 0 && item.Quota > 0 {
			quotaMap[item.UserID] += int64(item.Quota)
		}
	}
	CacheQuotaDataLock.Unlock()

	sortedIDs := make([]int, 0, len(quotaMap))
	for uid := range quotaMap {
		sortedIDs = append(sortedIDs, uid)
	}
	sort.Slice(sortedIDs, func(i, j int) bool {
		return quotaMap[sortedIDs[i]] > quotaMap[sortedIDs[j]]
	})

	userTodayQuotaCache = userTodayQuotaCacheEntry{
		lastUpdate:    time.Now(),
		dayStart:      todayStart,
		quotaMap:      quotaMap,
		sortedUserIDs: sortedIDs,
	}
	return quotaMap, sortedIDs, nil
}

type UserConsumptionCandidate struct {
	Username           string `json:"username"`
	TodayConsumedQuota int64  `json:"today_consumed_quota"`
	DailyConsumedQuota int64  `json:"daily_consumed_quota"`
	TotalConsumedQuota int64  `json:"total_consumed_quota"`
	RemainQuota        int64  `json:"remain_quota"`
	Group              string `json:"group"`
}

var (
	todayConsumptionUsersCache    []UserConsumptionCandidate
	todayConsumptionUsersCacheExp time.Time
	todayConsumptionUsersCacheMu  sync.RWMutex
	todayConsumptionUsersGroup    singleflight.Group
)

func refreshTodayConsumptionUsers() ([]UserConsumptionCandidate, error) {
	val, err, _ := todayConsumptionUsersGroup.Do("today_consumption_users", func() (any, error) {
		now := time.Now()
		todayStart := shanghaiTodayStartUnix()
		yesterdayStart := todayStart - 86400
		last24hStart := now.Unix() - 86400

		var quotaDB *gorm.DB = LOG_DB
		if quotaDB == nil {
			quotaDB = DB
		}

		type userQuotaRow struct {
			Username       string `gorm:"column:username"`
			TodayQuota     int64  `gorm:"column:today_quota"`
			YesterdayQuota int64  `gorm:"column:yesterday_quota"`
			Last24hQuota   int64  `gorm:"column:last_24h_quota"`
		}
		var rows []userQuotaRow
		var err error
		if DB != nil {
			err = DB.Table("quota_data").
				Select(
					"username, "+
						"COALESCE(SUM(CASE WHEN created_at >= ? THEN quota ELSE 0 END), 0) AS today_quota, "+
						"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN quota ELSE 0 END), 0) AS yesterday_quota, "+
						"COALESCE(SUM(CASE WHEN created_at >= ? THEN quota ELSE 0 END), 0) AS last_24h_quota",
					todayStart, yesterdayStart, todayStart, last24hStart,
				).
				Where("created_at >= ? AND username != ''", yesterdayStart).
				Group("username").
				Having("SUM(quota) > 0").
				Order("today_quota DESC, last_24h_quota DESC").
				Scan(&rows).Error
		}
		if (err != nil || len(rows) == 0) && quotaDB != nil {
			err = quotaDB.Table("logs").
				Select(
					"username, "+
						"COALESCE(SUM(CASE WHEN created_at >= ? THEN quota ELSE 0 END), 0) AS today_quota, "+
						"COALESCE(SUM(CASE WHEN created_at >= ? AND created_at < ? THEN quota ELSE 0 END), 0) AS yesterday_quota, "+
						"COALESCE(SUM(CASE WHEN created_at >= ? THEN quota ELSE 0 END), 0) AS last_24h_quota",
					todayStart, yesterdayStart, todayStart, last24hStart,
				).
				Where("type = ? AND created_at >= ? AND username != ''", LogTypeConsume, yesterdayStart).
				Group("username").
				Having("SUM(quota) > 0").
				Order("today_quota DESC, last_24h_quota DESC").
				Scan(&rows).Error
			if err != nil {
				return nil, err
			}
		}

		rowMap := make(map[string]*userQuotaRow, len(rows)+16)
		orderedRows := make([]*userQuotaRow, 0, len(rows)+16)
		for i := range rows {
			r := &rows[i]
			if r.Username == "" {
				continue
			}
			rowMap[r.Username] = r
			orderedRows = append(orderedRows, r)
		}
		CacheQuotaDataLock.Lock()
		for _, item := range CacheQuotaData {
			if item == nil || item.Username == "" || item.Quota <= 0 || item.CreatedAt < yesterdayStart {
				continue
			}
			r, exists := rowMap[item.Username]
			if !exists {
				r = &userQuotaRow{Username: item.Username}
				rowMap[item.Username] = r
				orderedRows = append(orderedRows, r)
			}
			q := int64(item.Quota)
			if item.CreatedAt >= todayStart {
				r.TodayQuota += q
			} else if item.CreatedAt >= yesterdayStart {
				r.YesterdayQuota += q
			}
			if item.CreatedAt >= last24hStart {
				r.Last24hQuota += q
			}
		}
		CacheQuotaDataLock.Unlock()
		sort.Slice(orderedRows, func(i, j int) bool {
			if orderedRows[i].TodayQuota != orderedRows[j].TodayQuota {
				return orderedRows[i].TodayQuota > orderedRows[j].TodayQuota
			}
			return orderedRows[i].Last24hQuota > orderedRows[j].Last24hQuota
		})

		type userMetaRow struct {
			Username  string `gorm:"column:username"`
			UsedQuota int64  `gorm:"column:used_quota"`
			Quota     int64  `gorm:"column:quota"`
			Group     string `gorm:"column:group"`
		}
		var userMetas []userMetaRow
		userMetaMap := make(map[string]userMetaRow)
		if err := DB.Unscoped().Model(&User{}).
			Select("username, used_quota, quota, \"group\"").
			Where("status = 1 AND username != ''").
			Order("used_quota DESC, id DESC").
			Scan(&userMetas).Error; err == nil {
			userMetaMap = make(map[string]userMetaRow, len(userMetas))
			for _, m := range userMetas {
				if m.Username != "" {
					userMetaMap[m.Username] = m
				}
			}
		}

		seenUsernames := make(map[string]bool, len(orderedRows)+len(userMetas))
		candidates := make([]UserConsumptionCandidate, 0, len(orderedRows)+len(userMetas))

		for _, row := range orderedRows {
			if row.Username != "" && !seenUsernames[row.Username] {
				seenUsernames[row.Username] = true
				meta := userMetaMap[row.Username]
				dailyQuota := row.TodayQuota
				if row.YesterdayQuota > dailyQuota {
					dailyQuota = row.YesterdayQuota
				}
				if row.Last24hQuota > dailyQuota {
					dailyQuota = row.Last24hQuota
				}
				candidates = append(candidates, UserConsumptionCandidate{
					Username:           row.Username,
					TodayConsumedQuota: row.TodayQuota,
					DailyConsumedQuota: dailyQuota,
					TotalConsumedQuota: meta.UsedQuota,
					RemainQuota:        meta.Quota,
					Group:              meta.Group,
				})
			}
		}

		for _, meta := range userMetas {
			if meta.Username != "" && !seenUsernames[meta.Username] {
				seenUsernames[meta.Username] = true
				candidates = append(candidates, UserConsumptionCandidate{
					Username:           meta.Username,
					TodayConsumedQuota: 0,
					DailyConsumedQuota: 0,
					TotalConsumedQuota: meta.UsedQuota,
					RemainQuota:        meta.Quota,
					Group:              meta.Group,
				})
			}
		}

		todayConsumptionUsersCacheMu.Lock()
		todayConsumptionUsersCache = candidates
		todayConsumptionUsersCacheExp = time.Now().Add(30 * time.Second)
		todayConsumptionUsersCacheMu.Unlock()

		return candidates, nil
	})
	if err != nil {
		return nil, err
	}
	return val.([]UserConsumptionCandidate), nil
}

func GetTodayConsumptionUsers() ([]UserConsumptionCandidate, error) {
	now := time.Now()
	todayConsumptionUsersCacheMu.RLock()
	cached := todayConsumptionUsersCache
	exp := todayConsumptionUsersCacheExp
	todayConsumptionUsersCacheMu.RUnlock()

	if cached != nil {
		if now.After(exp) {
			go func() {
				_, _ = refreshTodayConsumptionUsers()
			}()
		}
		return cached, nil
	}

	return refreshTodayConsumptionUsers()
}

func applyUserConsumedQuota(users []*User) {
	if len(users) == 0 {
		return
	}
	quotaMap, _, err := getTodayUserConsumptionMap()
	if err != nil {
		common.SysError("failed to get today consumption map: " + err.Error())
	}
	for _, u := range users {
		if u != nil {
			u.TotalConsumedQuota = int64(u.UsedQuota)
			if quotaMap != nil {
				u.TodayConsumedQuota = quotaMap[u.Id]
			}
		}
	}
}

func getAllUsersSortedByToday(db *gorm.DB, startIdx int, num int, sortOrder string, total int64) ([]*User, error) {
	if total == 0 || startIdx >= int(total) || num <= 0 {
		return []*User{}, nil
	}

	_, sortedActiveUserIDs, err := getTodayUserConsumptionMap()
	if err != nil {
		return nil, err
	}

	ascending := strings.EqualFold(sortOrder, "asc")
	var pageUsers []*User

	if !ascending {
		// Descending: active users with consumption > 0 come first
		activeCount := len(sortedActiveUserIDs)

		if startIdx < activeCount {
			end := startIdx + num
			if end > activeCount {
				end = activeCount
			}
			activeSlice := sortedActiveUserIDs[startIdx:end]
			if len(activeSlice) > 0 {
				var fetched []*User
				if err := db.Unscoped().Where("id IN ?", activeSlice).Omit("password", "access_token").Find(&fetched).Error; err != nil {
					return nil, err
				}
				fetchedMap := make(map[int]*User, len(fetched))
				for _, u := range fetched {
					fetchedMap[u.Id] = u
				}
				for _, id := range activeSlice {
					if u, ok := fetchedMap[id]; ok {
						pageUsers = append(pageUsers, u)
					}
				}
			}

			needed := num - len(pageUsers)
			if needed > 0 {
				var zeroUsers []*User
				zeroQuery := db.Unscoped().Model(&User{})
				if activeCount > 0 {
					zeroQuery = zeroQuery.Where("id NOT IN ?", sortedActiveUserIDs)
				}
				if err := zeroQuery.Order("quota desc, id desc").Limit(needed).Omit("password", "access_token").Find(&zeroUsers).Error; err != nil {
					return nil, err
				}
				pageUsers = append(pageUsers, zeroUsers...)
			}
		} else {
			zeroOffset := startIdx - activeCount
			var zeroUsers []*User
			zeroQuery := db.Unscoped().Model(&User{})
			if activeCount > 0 {
				zeroQuery = zeroQuery.Where("id NOT IN ?", sortedActiveUserIDs)
			}
			if err := zeroQuery.Order("quota desc, id desc").Offset(zeroOffset).Limit(num).Omit("password", "access_token").Find(&zeroUsers).Error; err != nil {
				return nil, err
			}
			pageUsers = zeroUsers
		}
	} else {
		// Ascending: users with 0 consumption come first, then active users in reverse order
		activeCount := len(sortedActiveUserIDs)
		zeroCount := int(total) - activeCount
		if zeroCount < 0 {
			zeroCount = 0
		}

		if startIdx < zeroCount {
			zeroQuery := db.Unscoped().Model(&User{})
			if activeCount > 0 {
				zeroQuery = zeroQuery.Where("id NOT IN ?", sortedActiveUserIDs)
			}
			var zeroUsers []*User
			if err := zeroQuery.Order("quota asc, id asc").Offset(startIdx).Limit(num).Omit("password", "access_token").Find(&zeroUsers).Error; err != nil {
				return nil, err
			}
			pageUsers = append(pageUsers, zeroUsers...)

			needed := num - len(pageUsers)
			if needed > 0 && activeCount > 0 {
				var activeAsc []int
				for i := activeCount - 1; i >= 0 && len(activeAsc) < needed; i-- {
					activeAsc = append(activeAsc, sortedActiveUserIDs[i])
				}
				if len(activeAsc) > 0 {
					var fetched []*User
					if err := db.Unscoped().Where("id IN ?", activeAsc).Omit("password", "access_token").Find(&fetched).Error; err != nil {
						return nil, err
					}
					fetchedMap := make(map[int]*User, len(fetched))
					for _, u := range fetched {
						fetchedMap[u.Id] = u
					}
					for _, id := range activeAsc {
						if u, ok := fetchedMap[id]; ok {
							pageUsers = append(pageUsers, u)
						}
					}
				}
			}
		} else {
			activeOffset := startIdx - zeroCount
			var activeAsc []int
			for i := activeCount - 1 - activeOffset; i >= 0 && len(activeAsc) < num; i-- {
				activeAsc = append(activeAsc, sortedActiveUserIDs[i])
			}
			if len(activeAsc) > 0 {
				var fetched []*User
				if err := db.Unscoped().Where("id IN ?", activeAsc).Omit("password", "access_token").Find(&fetched).Error; err != nil {
					return nil, err
				}
				fetchedMap := make(map[int]*User, len(fetched))
				for _, u := range fetched {
					fetchedMap[u.Id] = u
				}
				for _, id := range activeAsc {
					if u, ok := fetchedMap[id]; ok {
						pageUsers = append(pageUsers, u)
					}
				}
			}
		}
	}

	applyUserConsumedQuota(pageUsers)
	return pageUsers, nil
}

func GetAllUsers(pageInfo *common.PageInfo, sortOptions ...UserSortOptions) (users []*User, total int64, err error) {
	order := resolveUserSortOptions(sortOptions)
	if order.SortBy == "today_consumed_quota" {
		err = DB.Unscoped().Model(&User{}).Count(&total).Error
		if err != nil {
			return nil, 0, err
		}
		users, err = getAllUsersSortedByToday(DB, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), order.SortOrder, total)
		if err != nil {
			return nil, 0, err
		}
		return users, total, nil
	}

	// Start transaction
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// Get total count within transaction
	err = tx.Unscoped().Model(&User{}).Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated users within same transaction
	err = order.Apply(tx.Unscoped()).Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Omit("password", "access_token").Find(&users).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	applyUserConsumedQuota(users)

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

func SearchUsers(keyword string, group string, role *int, status *int, startIdx int, num int, sortOptions ...UserSortOptions) ([]*User, int64, error) {
	var users []*User
	var total int64
	var err error

	// 构建基础查询
	query := DB.Unscoped().Model(&User{})

	likeOp := mainLikeOp()

	// 构建搜索条件
	likeCondition := fmt.Sprintf("username %s ? OR email %s ? OR display_name %s ?", likeOp, likeOp, likeOp)
	likeArgs := []any{"%" + keyword + "%", "%" + keyword + "%", "%" + keyword + "%"}

	// 尝试将关键字转换为整数ID
	keywordInt, err := strconv.Atoi(keyword)
	if err == nil {
		// 如果是数字，同时搜索ID和其他字段
		likeCondition = "id = ? OR " + likeCondition
		likeArgs = append([]any{keywordInt}, likeArgs...)
	}

	query = query.Where("("+likeCondition+")", likeArgs...)
	if group != "" {
		escapedGroup := strings.NewReplacer(
			"!", "!!",
			"%", "!%",
			"_", "!_",
		).Replace(group)
		pattern := "%," + escapedGroup + ",%"
		if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
			query = query.Where(commonGroupCol+" = ? OR CONCAT(',', "+commonGroupCol+", ',') "+likeOp+" ? ESCAPE '!'", group, pattern)
		} else {
			query = query.Where(commonGroupCol+" = ? OR (',' || "+commonGroupCol+" || ',') "+likeOp+" ? ESCAPE '!'", group, pattern)
		}
	}
	if role != nil {
		query = query.Where("role = ?", *role)
	}
	if status != nil {
		if *status == -1 {
			query = query.Where("deleted_at IS NOT NULL")
		} else {
			query = query.Where("deleted_at IS NULL").Where("status = ?", *status)
		}
	}

	order := resolveUserSortOptions(sortOptions)
	if order.SortBy == "today_consumed_quota" {
		var matchingUserIDs []int
		if err := query.Pluck("id", &matchingUserIDs).Error; err != nil {
			return nil, 0, err
		}
		total = int64(len(matchingUserIDs))
		if total == 0 || startIdx >= len(matchingUserIDs) || num <= 0 {
			return []*User{}, total, nil
		}

		quotaMap, _, _ := getTodayUserConsumptionMap()

		type idQuota struct {
			ID    int `gorm:"column:id"`
			Quota int `gorm:"column:quota"`
		}
		var iq []idQuota
		DB.Unscoped().Model(&User{}).Where("id IN ?", matchingUserIDs).Select("id, quota").Find(&iq)
		balanceMap := make(map[int]int, len(iq))
		for _, item := range iq {
			balanceMap[item.ID] = item.Quota
		}

		ascending := strings.EqualFold(order.SortOrder, "asc")
		sort.Slice(matchingUserIDs, func(i, j int) bool {
			var qI, qJ int64
			if quotaMap != nil {
				qI = quotaMap[matchingUserIDs[i]]
				qJ = quotaMap[matchingUserIDs[j]]
			}
			if qI == qJ {
				if balanceMap[matchingUserIDs[i]] != balanceMap[matchingUserIDs[j]] {
					return balanceMap[matchingUserIDs[i]] > balanceMap[matchingUserIDs[j]]
				}
				return matchingUserIDs[i] > matchingUserIDs[j]
			}
			if ascending {
				return qI < qJ
			}
			return qI > qJ
		})

		endIdx := startIdx + num
		if endIdx > len(matchingUserIDs) {
			endIdx = len(matchingUserIDs)
		}
		pageIDs := matchingUserIDs[startIdx:endIdx]

		var fetchedUsers []*User
		if err := DB.Unscoped().Where("id IN ?", pageIDs).Omit("password", "access_token").Find(&fetchedUsers).Error; err != nil {
			return nil, 0, err
		}

		userMap := make(map[int]*User, len(fetchedUsers))
		for _, u := range fetchedUsers {
			userMap[u.Id] = u
		}
		users = make([]*User, 0, len(pageIDs))
		for _, id := range pageIDs {
			if u, ok := userMap[id]; ok {
				users = append(users, u)
			}
		}

		applyUserConsumedQuota(users)
		return users, total, nil
	}

	// 获取总数
	err = query.Count(&total).Error
	if err != nil {
		return nil, 0, err
	}

	// 获取分页数据
	err = order.Apply(query.Omit("password", "access_token")).Limit(num).Offset(startIdx).Find(&users).Error
	if err != nil {
		return nil, 0, err
	}

	applyUserConsumedQuota(users)
	return users, total, nil
}

func GetUserById(id int, selectAll bool) (*User, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	user := User{Id: id}
	var err error = nil
	if selectAll {
		err = DB.First(&user, "id = ?", id).Error
	} else {
		err = DB.Omit("password", "access_token").First(&user, "id = ?", id).Error
	}
	return &user, err
}

// GetSelfUserById reads dashboard profile data and password existence in one
// query. The password hash and management access token are never selected.
func GetSelfUserById(id int) (*User, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	var profile struct {
		User
		HasPassword bool `gorm:"column:has_password"`
	}
	err := DB.Model(&User{}).Select([]string{
		"id", "username", "display_name", "role", "status", "email",
		"github_id", "discord_id", "oidc_id", "wechat_id", "telegram_id",
		"group", "quota", "used_quota", "request_count", "aff_code", "aff_count",
		"aff_quota", "aff_history", "inviter_id", "linux_do_id", "setting",
		"stripe_customer", "auth_version",
		"CASE WHEN password <> '' THEN 1 ELSE 0 END AS has_password",
	}).First(&profile, "id = ?", id).Error
	profile.User.HasPassword = profile.HasPassword
	return &profile.User, err
}

func GetUserIdByAffCode(affCode string) (int, error) {
	if affCode == "" {
		return 0, errors.New("affCode 为空！")
	}
	var user User
	err := DB.Select("id").First(&user, "aff_code = ?", affCode).Error
	return user.Id, err
}

func DeleteUserById(id int) (err error) {
	if id == 0 {
		return errors.New("id 为空！")
	}
	user := User{Id: id}
	return user.Delete()
}

func HardDeleteUserById(id int) error {
	if id == 0 {
		return errors.New("id 为空！")
	}
	user := User{Id: id}
	return user.HardDelete()
}

func inviteUser(inviterId int) error {
	result := DB.Model(&User{}).Where("id = ?", inviterId).Updates(map[string]any{
		"aff_count":   gorm.Expr("aff_count + ?", 1),
		"aff_quota":   gorm.Expr("aff_quota + ?", common.QuotaForInviter),
		"aff_history": gorm.Expr("aff_history + ?", common.QuotaForInviter),
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func (user *User) TransferAffQuotaToQuota(quota int) error {
	// 检查quota是否小于最小额度
	if float64(quota) < common.QuotaPerUnit {
		return fmt.Errorf("转移额度最小为%s！", logger.LogQuota(common.QuotaFromFloat(common.QuotaPerUnit)))
	}

	// 开始数据库事务
	tx := DB.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	defer tx.Rollback() // 确保在函数退出时事务能回滚

	// 加锁查询用户以确保数据一致性
	err := lockForUpdate(tx).First(user, user.Id).Error
	if err != nil {
		return err
	}

	// 再次检查用户的AffQuota是否足够
	if user.AffQuota < quota {
		return errors.New("邀请额度不足！")
	}

	// 更新用户额度
	user.AffQuota -= quota
	user.Quota += quota

	// 保存用户状态
	if err := tx.Save(user).Error; err != nil {
		return err
	}

	// 提交事务
	return tx.Commit().Error
}

var ErrIPRegisterLimitReached = errors.New("同一 IP 最多只允许注册 2 个账号")

func (user *User) prepareForInsert(tx *gorm.DB) error {
	user.Email = NormalizeEmail(user.Email)
	if err := ensureEmailAvailableWithTx(tx, user.Email, 0); err != nil {
		return err
	}
	user.RegisterIP = strings.TrimSpace(user.RegisterIP)
	if user.RegisterIP != "" {
		if err := ensureRegisterIPAvailableWithTx(tx, user.RegisterIP); err != nil {
			return err
		}
	}
	if user.Password == "" {
		return nil
	}
	var err error
	user.Password, err = common.HashAccountPassword(user.Password)
	return err
}

func ensureRegisterIPAvailableWithTx(tx *gorm.DB, ip string) error {
	if common.MaxUsersPerIP <= 0 {
		return nil
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return nil
	}
	var count int64
	if err := tx.Unscoped().Model(&User{}).Where("register_ip = ?", ip).Count(&count).Error; err != nil {
		return err
	}
	if count >= int64(common.MaxUsersPerIP) {
		return ErrIPRegisterLimitReached
	}
	return nil
}

func CountUsersByRegisterIP(ip string) (int64, error) {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return 0, nil
	}
	var count int64
	err := DB.Unscoped().Model(&User{}).Where("register_ip = ?", ip).Count(&count).Error
	return count, err
}

func CheckRegisterIPAvailable(ip string) error {
	if common.MaxUsersPerIP <= 0 {
		return nil
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return nil
	}
	count, err := CountUsersByRegisterIP(ip)
	if err != nil {
		return err
	}
	if count >= int64(common.MaxUsersPerIP) {
		return ErrIPRegisterLimitReached
	}
	return nil
}

// BindEmailToUser atomically checks email availability and assigns it to the
// user, serializing concurrent binds of the same email so two accounts cannot
// end up sharing one address. The email is normalized before check and store.
func BindEmailToUser(user *User, email string) error {
	email = NormalizeEmail(email)
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return withNormalizedEmailLock(tx, email, func(tx *gorm.DB) error {
			if err := ensureEmailAvailableWithTx(tx, email, user.Id); err != nil {
				return err
			}
			user.Email = email
			return user.UpdateWithTx(tx, false)
		})
	}); err != nil {
		return err
	}
	return updateUserCache(*user)
}

func ensureEmailAvailableWithTx(tx *gorm.DB, email string, excludeUserID int) error {
	email = NormalizeEmail(email)
	if email == "" {
		return nil
	}
	query := emailQuery(tx, email)
	if excludeUserID > 0 {
		query = query.Where("id <> ?", excludeUserID)
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrEmailAlreadyTaken
	}
	return nil
}

func (user *User) Insert(inviterId int) error {
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return withNormalizedEmailLock(tx, user.Email, func(tx *gorm.DB) error {
			if err := user.prepareForInsert(tx); err != nil {
				return err
			}
			user.Quota = common.QuotaForNewUser
			user.AffCode = common.GetRandomString(4)

			// 初始化用户设置，包括默认的边栏配置
			if user.Setting == "" {
				defaultSetting := dto.UserSetting{}
				// 这里暂时不设置SidebarModules，因为需要在用户创建后根据角色设置
				user.SetSetting(defaultSetting)
			}

			return tx.Create(user).Error
		})
	}); err != nil {
		return err
	}

	user.finishInsert(inviterId)
	return nil
}

func (user *User) finishInsert(inviterId int) {
	// 用户创建成功后，根据角色初始化边栏配置
	// 需要重新获取用户以确保有正确的ID和Role
	var createdUser User
	if err := DB.Where("username = ?", user.Username).First(&createdUser).Error; err == nil {
		// 生成基于角色的默认边栏配置
		defaultSidebarConfig := generateDefaultSidebarConfigForRole(createdUser.Role)
		if defaultSidebarConfig != "" {
			currentSetting := createdUser.GetSetting()
			currentSetting.SidebarModules = defaultSidebarConfig
			createdUser.SetSetting(currentSetting)
			createdUser.Update(false)
			common.SysLog(fmt.Sprintf("为新用户 %s (角色: %d) 初始化边栏配置", createdUser.Username, createdUser.Role))
		}
	}

	if common.QuotaForNewUser > 0 {
		RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("新用户注册赠送 %s", logger.LogQuota(common.QuotaForNewUser)))
	}
	if inviterId != 0 && operation_setting.IsPaymentComplianceConfirmed() {
		if common.QuotaForInvitee > 0 {
			_ = IncreaseUserQuota(user.Id, common.QuotaForInvitee, true)
			RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("使用邀请码赠送 %s", logger.LogQuota(common.QuotaForInvitee)))
		}
		if common.QuotaForInviter > 0 {
			//_ = IncreaseUserQuota(inviterId, common.QuotaForInviter)
			RecordLog(inviterId, LogTypeSystem, fmt.Sprintf("邀请用户赠送 %s", logger.LogQuota(common.QuotaForInviter)))
			_ = inviteUser(inviterId)
		}
	}
}

func (user *User) FinishInsert(inviterId int) {
	user.finishInsert(inviterId)
}

// InsertWithTx inserts a new user within an existing transaction.
// This is used for OAuth registration where user creation and binding need to be atomic.
// Post-creation tasks (sidebar config, logs, inviter rewards) are handled after the transaction commits.
func (user *User) InsertWithTx(tx *gorm.DB, inviterId int) error {
	return withNormalizedEmailLock(tx, user.Email, func(tx *gorm.DB) error {
		if err := user.prepareForInsert(tx); err != nil {
			return err
		}
		user.Quota = common.QuotaForNewUser
		user.AffCode = common.GetRandomString(4)

		// 初始化用户设置
		if user.Setting == "" {
			defaultSetting := dto.UserSetting{}
			user.SetSetting(defaultSetting)
		}

		return tx.Create(user).Error
	})
}

// FinalizeOAuthUserCreation performs post-transaction tasks for OAuth user creation.
// This should be called after the transaction commits successfully.
func (user *User) FinalizeOAuthUserCreation(inviterId int) {
	// 用户创建成功后，根据角色初始化边栏配置
	var createdUser User
	if err := DB.Where("id = ?", user.Id).First(&createdUser).Error; err == nil {
		defaultSidebarConfig := generateDefaultSidebarConfigForRole(createdUser.Role)
		if defaultSidebarConfig != "" {
			currentSetting := createdUser.GetSetting()
			currentSetting.SidebarModules = defaultSidebarConfig
			createdUser.SetSetting(currentSetting)
			createdUser.Update(false)
			common.SysLog(fmt.Sprintf("为新用户 %s (角色: %d) 初始化边栏配置", createdUser.Username, createdUser.Role))
		}
	}

	if common.QuotaForNewUser > 0 {
		RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("新用户注册赠送 %s", logger.LogQuota(common.QuotaForNewUser)))
	}
	if inviterId != 0 && operation_setting.IsPaymentComplianceConfirmed() {
		if common.QuotaForInvitee > 0 {
			_ = IncreaseUserQuota(user.Id, common.QuotaForInvitee, true)
			RecordLog(user.Id, LogTypeSystem, fmt.Sprintf("使用邀请码赠送 %s", logger.LogQuota(common.QuotaForInvitee)))
		}
		if common.QuotaForInviter > 0 {
			RecordLog(inviterId, LogTypeSystem, fmt.Sprintf("邀请用户赠送 %s", logger.LogQuota(common.QuotaForInviter)))
			_ = inviteUser(inviterId)
		}
	}
}

func (user *User) Update(updatePassword bool) error {
	var previousAuthVersion int64
	if err := DB.Model(&User{}).Where("id = ?", user.Id).Select("auth_version").Find(&previousAuthVersion).Error; err != nil {
		return err
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return user.UpdateWithTx(tx, updatePassword)
	}); err != nil {
		return err
	}
	if err := updateUserCache(*user); err != nil {
		return err
	}
	if user.AuthVersion > previousAuthVersion {
		_, err := RevokeAllUserSessions(user.Id, "user_security_changed")
		return err
	}
	return nil
}

func (user *User) UpdateWithTx(tx *gorm.DB, updatePassword bool) error {
	var err error
	if updatePassword {
		user.Password, err = common.HashAccountPassword(user.Password)
		if err != nil {
			return err
		}
	}
	newUser := *user
	current := User{}
	if err = tx.First(&current, user.Id).Error; err != nil {
		return err
	}
	// Updates(struct) ignores zero values. Match that behavior when deciding
	// whether this request actually changes authentication-sensitive state;
	// partial self-profile updates intentionally leave role/status/group empty.
	authChanged := (updatePassword && current.Password != newUser.Password) ||
		(newUser.Role != 0 && current.Role != newUser.Role) ||
		(newUser.Status != 0 && current.Status != newUser.Status) ||
		(newUser.Group != "" && current.Group != newUser.Group)
	if authChanged {
		newUser.AuthVersion, err = IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
	}
	if err = tx.Model(&current).Omit(
		"access_token",
		"quota",
		"used_quota",
		"request_count",
		"aff_count",
		"aff_quota",
		"aff_history",
		"auth_version",
	).Updates(newUser).Error; err != nil {
		return err
	}
	return tx.First(user, user.Id).Error
}

func (user *User) Edit(updatePassword bool) error {
	var previousAuthVersion int64
	if err := DB.Model(&User{}).Where("id = ?", user.Id).Select("auth_version").Find(&previousAuthVersion).Error; err != nil {
		return err
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		return user.EditWithTx(tx, updatePassword)
	}); err != nil {
		return err
	}
	if err := updateUserCache(*user); err != nil {
		return err
	}
	if user.AuthVersion > previousAuthVersion {
		_, err := RevokeAllUserSessions(user.Id, "user_security_changed")
		return err
	}
	return nil
}

func (user *User) EditWithTx(tx *gorm.DB, updatePassword bool) error {
	var err error
	if updatePassword {
		user.Password, err = common.HashAccountPassword(user.Password)
		if err != nil {
			return err
		}
	}

	newUser := *user
	updates := map[string]any{
		"username":     newUser.Username,
		"display_name": newUser.DisplayName,
		"group":        newUser.Group,
		"remark":       newUser.Remark,
		"setting":      newUser.Setting,
	}
	if updatePassword {
		updates["password"] = newUser.Password
	}

	current := User{}
	if err = tx.First(&current, user.Id).Error; err != nil {
		return err
	}
	authChanged := (updatePassword && current.Password != newUser.Password) || current.Group != newUser.Group
	if authChanged {
		newUser.AuthVersion, err = IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
	}
	if err = tx.Model(&current).Updates(updates).Error; err != nil {
		return err
	}
	return tx.First(user, user.Id).Error
}

func (user *User) ClearBinding(bindingType string) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}

	bindingColumnMap := map[string]string{
		"email":    "email",
		"github":   "github_id",
		"discord":  "discord_id",
		"oidc":     "oidc_id",
		"wechat":   "wechat_id",
		"telegram": "telegram_id",
		"linuxdo":  "linux_do_id",
	}

	column, ok := bindingColumnMap[bindingType]
	if !ok {
		return errors.New("invalid binding type")
	}

	if err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&User{}).Where("id = ?", user.Id).Update(column, "").Error; err != nil {
			return err
		}
		if bindingType == ExternalIdentityProviderTelegram {
			return ReleaseExternalIdentityWithTx(tx, ExternalIdentityProviderTelegram, user.Id)
		}
		return nil
	}); err != nil {
		return err
	}

	if err := DB.Where("id = ?", user.Id).First(user).Error; err != nil {
		return err
	}

	return updateUserCache(*user)
}

func (user *User) Delete() error {
	return user.delete(nil)
}

func DeleteUserForSession(identity AuthSessionIdentity) error {
	user := User{Id: identity.UserID}
	return user.delete(&identity)
}

func (user *User) delete(identity *AuthSessionIdentity) error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	var nextAuthVersion int64
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if identity != nil {
			if err := ValidateAuthSessionWithTx(tx, *identity); err != nil {
				return err
			}
			var role int
			if err := tx.Model(&User{}).Where("id = ?", user.Id).Select("role").Scan(&role).Error; err != nil {
				return err
			}
			if role == common.RoleRootUser {
				return ErrCannotDeleteRootUser
			}
		}
		var err error
		nextAuthVersion, err = IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
		return tx.Delete(user).Error
	}); err != nil {
		return err
	}
	if err := publishCommittedUserAuthVersion(user.Id, nextAuthVersion); err != nil {
		return err
	}
	if _, err := RevokeAllUserSessions(user.Id, "user_deleted"); err != nil {
		return err
	}
	return invalidateUserCache(user.Id)
}

func (user *User) HardDelete() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	var tokens []Token
	var deletedAuthVersion int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		deletedAuthVersion, err = IncrementUserAuthVersionWithTx(tx, user.Id)
		if err != nil {
			return err
		}
		if common.RedisEnabled {
			if err := tx.Unscoped().Select("id", commonKeyCol).Where("user_id = ?", user.Id).Find(&tokens).Error; err != nil {
				return err
			}
		}
		if err := deleteUserAuthenticationData(tx, user.Id); err != nil {
			return err
		}
		return tx.Unscoped().Delete(user).Error
	})
	if err != nil {
		return err
	}
	if err := publishCommittedUserAuthVersion(user.Id, deletedAuthVersion); err != nil {
		common.SysError(fmt.Sprintf("failed to publish auth tombstone after hard deleting user %d: %v", user.Id, err))
	}
	if err := invalidateTokensCache(tokens); err != nil {
		common.SysError(fmt.Sprintf("failed to invalidate token cache after hard deleting user %d: %v", user.Id, err))
	}
	if err := invalidateUserCache(user.Id); err != nil {
		common.SysError(fmt.Sprintf("failed to invalidate user cache after hard deleting user %d: %v", user.Id, err))
	}
	return nil
}

func deleteUserAuthenticationData(tx *gorm.DB, userId int) error {
	if err := releaseAllExternalIdentitiesWithTx(tx, userId); err != nil {
		return err
	}
	for _, authenticationData := range []any{
		&TwoFABackupCode{},
		&TwoFA{},
		&UserSession{},
		&AuthFlow{},
		&PasskeyCredential{},
		&Token{},
	} {
		if err := tx.Unscoped().Where("user_id = ?", userId).Delete(authenticationData).Error; err != nil {
			return err
		}
	}
	return deleteUserOAuthBindingsByUserId(tx, userId)
}

// ValidateAndFill check password & user status
func (user *User) ValidateAndFill() (err error) {
	// When querying with struct, GORM will only query with non-zero fields,
	// that means if your field's value is 0, '', false or other zero values,
	// it won't be used to build query conditions
	password := user.Password
	username := strings.TrimSpace(user.Username)
	if username == "" || password == "" {
		return ErrUserEmptyCredentials
	}
	// find by username or email
	err = DB.Where("username = ? OR email = ?", username, username).First(user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidCredentials
		}
		return fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	if user.Password == "" {
		return ErrInvalidCredentials
	}
	okay := common.ValidatePasswordAndHash(password, user.Password)
	if !okay || user.Status != common.UserStatusEnabled {
		return ErrInvalidCredentials
	}
	return nil
}

func (user *User) FillUserById() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	DB.Where(User{Id: user.Id}).First(user)
	return nil
}

func (user *User) FillUserByEmail() error {
	if user.Email == "" {
		return errors.New("email 为空！")
	}
	DB.Where(User{Email: user.Email}).First(user)
	return nil
}

func (user *User) FillUserByGitHubId() error {
	if user.GitHubId == "" {
		return errors.New("GitHub id 为空！")
	}
	DB.Where(User{GitHubId: user.GitHubId}).First(user)
	return nil
}

// UpdateGitHubId updates the user's GitHub ID (used for migration from login to numeric ID)
func (user *User) UpdateGitHubId(newGitHubId string) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}
	return DB.Model(user).Update("github_id", newGitHubId).Error
}

func (user *User) FillUserByDiscordId() error {
	if user.DiscordId == "" {
		return errors.New("discord id 为空！")
	}
	DB.Where(User{DiscordId: user.DiscordId}).First(user)
	return nil
}

func (user *User) FillUserByOidcId() error {
	if user.OidcId == "" {
		return errors.New("oidc id 为空！")
	}
	DB.Where(User{OidcId: user.OidcId}).First(user)
	return nil
}

func (user *User) FillUserByWeChatId() error {
	if user.WeChatId == "" {
		return errors.New("WeChat id 为空！")
	}
	DB.Where(User{WeChatId: user.WeChatId}).First(user)
	return nil
}

func (user *User) FillUserByTelegramId() error {
	if user.TelegramId == "" {
		return errors.New("Telegram id 为空！")
	}
	err := DB.Where(User{TelegramId: user.TelegramId}).First(user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errors.New("该 Telegram 账户未绑定")
	}
	return nil
}

func IsEmailAlreadyTaken(email string) bool {
	count, err := CountUsersByEmail(email)
	return err == nil && count > 0
}

func GetUniqueUserByEmail(email string) (*User, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return nil, ErrEmailNotFound
	}
	var users []User
	if err := DB.Where("LOWER(email) = ?", email).Limit(2).Find(&users).Error; err != nil {
		return nil, err
	}
	switch len(users) {
	case 0:
		return nil, ErrEmailNotFound
	case 1:
		return &users[0], nil
	default:
		return nil, ErrEmailAmbiguous
	}
}

func IsWeChatIdAlreadyTaken(wechatId string) bool {
	return DB.Unscoped().Where("wechat_id = ?", wechatId).Find(&User{}).RowsAffected == 1
}

func IsGitHubIdAlreadyTaken(githubId string) bool {
	return DB.Unscoped().Where("github_id = ?", githubId).Find(&User{}).RowsAffected == 1
}

func IsDiscordIdAlreadyTaken(discordId string) bool {
	return DB.Unscoped().Where("discord_id = ?", discordId).Find(&User{}).RowsAffected == 1
}

func IsOidcIdAlreadyTaken(oidcId string) bool {
	return DB.Where("oidc_id = ?", oidcId).Find(&User{}).RowsAffected == 1
}

func IsTelegramIdAlreadyTaken(telegramId string) bool {
	return DB.Unscoped().Where("telegram_id = ?", telegramId).Find(&User{}).RowsAffected == 1
}

func ResetUserPasswordByEmail(email string, password string) error {
	if email == "" || password == "" {
		return errors.New("邮箱地址或密码为空！")
	}
	user, err := GetUniqueUserByEmail(email)
	if err != nil {
		return err
	}
	hashedPassword, err := common.HashAccountPassword(password)
	if err != nil {
		return err
	}
	if err = DB.Transaction(func(tx *gorm.DB) error {
		if _, err := IncrementUserAuthVersionWithTx(tx, user.Id); err != nil {
			return err
		}
		return tx.Model(&User{}).Where("id = ?", user.Id).Update("password", hashedPassword).Error
	}); err != nil {
		return err
	}
	if err := PublishUserAuthCache(user.Id); err != nil {
		return err
	}
	_, err = RevokeAllUserSessions(user.Id, "password_reset")
	return err
}

func IsAdmin(userId int) bool {
	if userId == 0 {
		return false
	}
	var user User
	err := DB.Where("id = ?", userId).Select("role").Find(&user).Error
	if err != nil {
		common.SysLog("no such user " + err.Error())
		return false
	}
	return user.Role >= common.RoleAdminUser
}

func ValidateAccessToken(token string) (*User, error) {
	if token == "" {
		return nil, nil
	}
	token = strings.Replace(token, "Bearer ", "", 1)
	user := &User{}
	err := DB.Where("access_token = ?", token).First(user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	return user, nil
}

// GetUserQuota gets quota from Redis first, falls back to DB if needed
func GetUserQuota(id int, fromDB bool) (quota int, err error) {
	if !fromDB && common.RedisEnabled {
		return getUserQuotaCache(id)
	}
	err = DB.Model(&User{}).Where("id = ?", id).Select("quota").Find(&quota).Error
	if err != nil {
		return 0, err
	}

	return quota, nil
}

func GetUserUsedQuota(id int) (quota int, err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Select("used_quota").Find(&quota).Error
	return quota, err
}

func GetUserEmail(id int) (email string, err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Select("email").Find(&email).Error
	return email, err
}

// GetUserGroup gets group from Redis first, falls back to DB if needed
func GetUserGroup(id int, fromDB bool) (group string, err error) {
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			gopool.Go(func() {
				if err := RefreshUserGroupCache(id); err != nil {
					common.SysLog("failed to update user group cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		group, err := getUserGroupCache(id)
		if err == nil {
			return group, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Model(&User{}).Where("id = ?", id).Select(commonGroupCol).Find(&group).Error
	if err != nil {
		return "", err
	}

	return group, nil
}

// GetUserSetting gets setting from Redis first, falls back to DB if needed
func GetUserSetting(id int, fromDB bool) (settingMap dto.UserSetting, err error) {
	var setting string
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			gopool.Go(func() {
				if err := updateUserSettingCache(id, setting); err != nil {
					common.SysLog("failed to update user setting cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		setting, err := getUserSettingCache(id)
		if err == nil {
			return setting, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	// can be nil setting
	var safeSetting sql.NullString
	err = DB.Model(&User{}).Where("id = ?", id).Select("setting").Find(&safeSetting).Error
	if err != nil {
		return settingMap, err
	}
	if safeSetting.Valid {
		setting = safeSetting.String
	} else {
		setting = ""
	}
	userBase := &UserBase{
		Setting: setting,
	}
	return userBase.GetSetting(), nil
}

func IncreaseUserQuota(id int, quota int, db bool) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if err := common.ValidateWalletQuota(quota); err != nil {
		return err
	}
	if !db && common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUserQuota, id, quota)
		gopool.Go(func() {
			if err := cacheIncrUserQuota(id, int64(quota)); err != nil {
				common.SysLog("failed to increase user quota: " + err.Error())
			}
		})
		return nil
	}
	if err := increaseUserQuota(id, quota); err != nil {
		return err
	}
	gopool.Go(func() {
		if err := cacheIncrUserQuota(id, int64(quota)); err != nil {
			common.SysLog("failed to increase user quota: " + err.Error())
		}
	})
	return nil
}

func increaseUserQuota(id int, quota int) (err error) {
	result := DB.Model(&User{}).
		Where("id = ? AND quota <= ?", id, common.MaxWalletQuota-quota).
		Update("quota", gorm.Expr("quota + ?", quota))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	var count int64
	if err := DB.Model(&User{}).Where("id = ?", id).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return ErrWalletQuotaLimitExceeded
}

func DecreaseUserQuota(id int, quota int, db bool) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	gopool.Go(func() {
		err := cacheDecrUserQuota(id, int64(quota))
		if err != nil {
			common.SysLog("failed to decrease user quota: " + err.Error())
		}
	})
	if !db && common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUserQuota, id, -quota)
		return nil
	}
	return decreaseUserQuota(id, quota)
}

func decreaseUserQuota(id int, quota int) (err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Update("quota", gorm.Expr("quota - ?", quota)).Error
	if err != nil {
		return err
	}
	return err
}

func DeltaUpdateUserQuota(id int, delta int) (err error) {
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		return IncreaseUserQuota(id, delta, false)
	} else {
		return DecreaseUserQuota(id, -delta, false)
	}
}

//func GetRootUserEmail() (email string) {
//	DB.Model(&User{}).Where("role = ?", common.RoleRootUser).Select("email").Find(&email)
//	return email
//}

func GetRootUser() (user *User) {
	DB.Where("role = ?", common.RoleRootUser).First(&user)
	return user
}

func UpdateUserLastLoginAt(id int) {
	if err := DB.Model(&User{}).Where("id = ?", id).Update("last_login_at", common.GetTimestamp()).Error; err != nil {
		common.SysLog("failed to update user last_login_at: " + err.Error())
	}
}

func UpdateUserUsedQuotaAndRequestCount(id int, quota int) {
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUsedQuota, id, quota)
		addNewRecord(BatchUpdateTypeRequestCount, id, 1)
		return
	}
	updateUserUsedQuotaAndRequestCount(id, quota, 1)
}

// UpdateUserUsedQuota adjusts accumulated usage without changing request count.
func UpdateUserUsedQuota(id int, quota int) {
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUsedQuota, id, quota)
		return
	}
	if err := DB.Model(&User{}).Where("id = ?", id).Update("used_quota", gorm.Expr("used_quota + ?", quota)).Error; err != nil {
		common.SysLog("failed to update user used quota: " + err.Error())
	}
}

func updateUserUsedQuotaAndRequestCount(id int, quota int, count int) {
	err := DB.Model(&User{}).Where("id = ?", id).Updates(
		map[string]any{
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"request_count": gorm.Expr("request_count + ?", count),
		},
	).Error
	if err != nil {
		common.SysLog("failed to update user used quota and request count: " + err.Error())
		return
	}

	//// 更新缓存
	//if err := invalidateUserCache(id); err != nil {
	//	common.SysError("failed to invalidate user cache: " + err.Error())
	//}
}

func updateUserQuotaUsedQuotaAndRequestCount(id int, quota int, usedQuota int, requestCount int) {
	if quota == 0 && usedQuota == 0 && requestCount == 0 {
		return
	}

	err := DB.Model(&User{}).Where("id = ?", id).Updates(
		map[string]any{
			"quota":         gorm.Expr("quota + ?", quota),
			"used_quota":    gorm.Expr("used_quota + ?", usedQuota),
			"request_count": gorm.Expr("request_count + ?", requestCount),
		},
	).Error
	if err != nil {
		common.SysLog("failed to batch update user quota, used quota and request count: " + err.Error())
	}
}

// GetUsernameById gets username from Redis first, falls back to DB if needed
func GetUsernameById(id int, fromDB bool) (username string, err error) {
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			gopool.Go(func() {
				if err := updateUserNameCache(id, username); err != nil {
					common.SysLog("failed to update user name cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		username, err := getUserNameCache(id)
		if err == nil {
			return username, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Model(&User{}).Where("id = ?", id).Select("username").Find(&username).Error
	if err != nil {
		return "", err
	}

	return username, nil
}

func IsLinuxDOIdAlreadyTaken(linuxDOId string) bool {
	var user User
	err := DB.Unscoped().Where("linux_do_id = ?", linuxDOId).First(&user).Error
	return !errors.Is(err, gorm.ErrRecordNotFound)
}

func (user *User) FillUserByLinuxDOId() error {
	if user.LinuxDOId == "" {
		return errors.New("linux do id is empty")
	}
	err := DB.Where("linux_do_id = ?", user.LinuxDOId).First(user).Error
	return err
}

func RootUserExists() bool {
	var user User
	err := DB.Where("role = ?", common.RoleRootUser).First(&user).Error
	if err != nil {
		return false
	}
	return true
}
