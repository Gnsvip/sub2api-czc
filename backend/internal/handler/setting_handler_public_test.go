//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type settingHandlerPublicRepoStub struct {
	values map[string]string
}

func (s *settingHandlerPublicRepoStub) Get(ctx context.Context, key string) (*service.Setting, error) {
	panic("unexpected Get call")
}

func (s *settingHandlerPublicRepoStub) GetValue(ctx context.Context, key string) (string, error) {
	panic("unexpected GetValue call")
}

func (s *settingHandlerPublicRepoStub) Set(ctx context.Context, key, value string) error {
	panic("unexpected Set call")
}

func (s *settingHandlerPublicRepoStub) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		if value, ok := s.values[key]; ok {
			out[key] = value
		}
	}
	return out, nil
}

func (s *settingHandlerPublicRepoStub) SetMultiple(ctx context.Context, settings map[string]string) error {
	panic("unexpected SetMultiple call")
}

func (s *settingHandlerPublicRepoStub) GetAll(ctx context.Context) (map[string]string, error) {
	panic("unexpected GetAll call")
}

func (s *settingHandlerPublicRepoStub) Delete(ctx context.Context, key string) error {
	panic("unexpected Delete call")
}

func TestSettingHandler_GetPublicSettings_ExposesForceEmailOnThirdPartySignup(t *testing.T) {
	gin.SetMode(gin.TestMode)

	repo := &settingHandlerPublicRepoStub{
		values: map[string]string{
			service.SettingKeyForceEmailOnThirdPartySignup: "true",
		},
	}
	h := NewSettingHandler(service.NewSettingService(repo, &config.Config{}), "test-version")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/settings/public", nil)

	h.GetPublicSettings(c)

	require.Equal(t, http.StatusOK, recorder.Code)

	var resp struct {
		Code int `json:"code"`
		Data struct {
			ForceEmailOnThirdPartySignup bool `json:"force_email_on_third_party_signup"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp))
	require.Equal(t, 0, resp.Code)
	require.True(t, resp.Data.ForceEmailOnThirdPartySignup)
}

func TestSettingHandler_GetPublicSettings_ExposesTencentCaptchaConfiguration(t *testing.T) {
	gin.SetMode(gin.TestMode)

	repo := &settingHandlerPublicRepoStub{
		values: map[string]string{
			service.SettingKeyTencentCaptchaEnabled: "true",
			service.SettingKeyTencentCaptchaAppID:   "123456789",
			service.SettingKeyTencentCaptchaRegion:  service.TencentCaptchaRegionINTL,
		},
	}
	h := NewSettingHandler(service.NewSettingService(repo, &config.Config{}), "test-version")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/settings/public", nil)

	h.GetPublicSettings(c)

	require.Equal(t, http.StatusOK, recorder.Code)

	var resp struct {
		Code int `json:"code"`
		Data struct {
			TencentCaptchaEnabled bool   `json:"tencent_captcha_enabled"`
			TencentCaptchaAppID   string `json:"tencent_captcha_app_id"`
			TencentCaptchaRegion  string `json:"tencent_captcha_region"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp))
	require.Equal(t, 0, resp.Code)
	require.True(t, resp.Data.TencentCaptchaEnabled)
	require.Equal(t, "123456789", resp.Data.TencentCaptchaAppID)
	require.Equal(t, service.TencentCaptchaRegionINTL, resp.Data.TencentCaptchaRegion)
}

func TestSettingHandler_GetPublicSettings_ExposesWeChatOAuthModeCapabilities(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewSettingHandler(service.NewSettingService(&settingHandlerPublicRepoStub{
		values: map[string]string{
			service.SettingKeyWeChatConnectEnabled:             "true",
			service.SettingKeyWeChatConnectAppID:               "wx-mp-app",
			service.SettingKeyWeChatConnectAppSecret:           "wx-mp-secret",
			service.SettingKeyWeChatConnectMode:                "mp",
			service.SettingKeyWeChatConnectScopes:              "snsapi_base",
			service.SettingKeyWeChatConnectOpenEnabled:         "true",
			service.SettingKeyWeChatConnectMPEnabled:           "true",
			service.SettingKeyWeChatConnectRedirectURL:         "https://api.example.com/api/v1/auth/oauth/wechat/callback",
			service.SettingKeyWeChatConnectFrontendRedirectURL: "/auth/wechat/callback",
		},
	}, &config.Config{}), "test-version")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/settings/public", nil)

	h.GetPublicSettings(c)

	require.Equal(t, http.StatusOK, recorder.Code)

	var resp struct {
		Code int `json:"code"`
		Data struct {
			WeChatOAuthEnabled     bool `json:"wechat_oauth_enabled"`
			WeChatOAuthOpenEnabled bool `json:"wechat_oauth_open_enabled"`
			WeChatOAuthMPEnabled   bool `json:"wechat_oauth_mp_enabled"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp))
	require.Equal(t, 0, resp.Code)
	require.True(t, resp.Data.WeChatOAuthEnabled)
	require.True(t, resp.Data.WeChatOAuthOpenEnabled)
	require.True(t, resp.Data.WeChatOAuthMPEnabled)
}

func TestWhiteLabelGuideAndStartupSettingsAgree(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, mode, document, chapters, display string
	}{
		{"not configured", "", "", "", "disabled"},
		{"retained draft", "bundled", "## Private draft", "", "disabled"},
		{"empty custom", "custom", "   ", "[]", "disabled"},
		{"copied brand", "custom", "## AiFxO", "", "disabled"},
		{"copied contact", "custom", "QQ群 806012241", "", "disabled"},
		{"copied chapter", "custom", "## Example", `[{"slug":"one","title":"QQ 1038539305","content":"## Example"}]`, "disabled"},
		{"copied link", "custom", "[Guide](/guide-content/)", "", "disabled"},
		{"local legacy document", "custom", "## Example", "", "custom"},
		{"local chapter", "custom", "", `[{"slug":"one","title":"Help","content":"## Example"}]`, "custom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &settingHandlerPublicRepoStub{values: map[string]string{
				service.SettingKeyWhiteLabelEnabled: "true",
				service.SettingKeySiteName:          "Example Gateway",
				service.SettingKeySiteLogo:          "data:image/png;base64,AAA=",
				service.SettingKeyAPIBaseURL:        "https://api.example.org/v1",
				service.SettingKeyContactInfo:       "support@example.org",
				service.SettingKeyDocURL:            "https://docs.example.org/",
				service.SettingKeyGuideDisplayMode:  tc.mode,
				service.SettingKeyGuideContent:      tc.document,
				service.SettingKeyGuideChapters:     tc.chapters,
				service.SettingKeyGuideRevisions:    `[{"version":1,"content":"admin-only history"}]`,
			}}
			svc := service.NewSettingService(repo, &config.Config{})
			h := NewSettingHandler(svc, "test-version")
			request := func(path string, handle gin.HandlerFunc) map[string]any {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/settings/"+path, nil)
				handle(c)
				require.Equal(t, http.StatusOK, rec.Code)
				require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
				var resp struct {
					Data map[string]any `json:"data"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
				return resp.Data
			}
			custom := tc.display == "custom"
			guide := request("guide", h.GetPublicGuide)
			require.Equal(t, tc.display, guide["display_mode"])
			require.Equal(t, custom, guide["has_custom_content"])
			require.NotContains(t, guide, "revisions")
			if custom {
				require.Equal(t, "## Example", guide["content"])
				require.Len(t, guide["chapters"], 1)
			} else {
				require.Empty(t, guide["content"])
				require.Empty(t, guide["chapters"])
			}

			raw, err := svc.GetPublicSettingsForInjection(t.Context())
			require.NoError(t, err)
			body, err := json.Marshal(raw)
			require.NoError(t, err)
			var injected map[string]any
			require.NoError(t, json.Unmarshal(body, &injected))
			for _, settings := range []map[string]any{request("public", h.GetPublicSettings), injected} {
				require.Equal(t, true, settings["white_label_enabled"])
				require.Equal(t, custom, settings["white_label_custom_guide"])
				for _, key := range []string{"site_name", "site_logo", "api_base_url", "contact_info", "doc_url"} {
					require.Equal(t, repo.values[key], settings[key])
				}
				for _, key := range []string{"guide_content", "guide_chapters", "guide_revisions"} {
					require.NotContains(t, settings, key)
				}
			}
		})
	}
}

func TestSettingHandler_GetPublicGuideHonorsDisplayMode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, mode := range []string{"", "invalid", service.GuideDisplayModeBundled, service.GuideDisplayModeCustom} {
		t.Run("mode_"+mode, func(t *testing.T) {
			repo := &settingHandlerPublicRepoStub{values: map[string]string{
				service.SettingKeyGuideDisplayMode: mode,
				service.SettingKeyGuideContent:     "## Retained custom content",
				service.SettingKeyGuideVersion:     "5",
				service.SettingKeyGuideRevisions:   `[{"version":4,"content":"admin-only history"}]`,
			}}
			h := NewSettingHandler(service.NewSettingService(repo, &config.Config{}), "test-version")
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/settings/guide", nil)
			h.GetPublicGuide(c)
			require.Equal(t, http.StatusOK, recorder.Code)
			var resp struct {
				Data struct {
					Content          string                 `json:"content"`
					Chapters         []service.GuideChapter `json:"chapters"`
					DisplayMode      string                 `json:"display_mode"`
					HasCustomContent bool                   `json:"has_custom_content"`
					Version          int                    `json:"version"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp))
			require.Equal(t, 5, resp.Data.Version)
			require.NotContains(t, recorder.Body.String(), "admin-only history")
			if mode == service.GuideDisplayModeCustom {
				require.Equal(t, service.GuideDisplayModeCustom, resp.Data.DisplayMode)
				require.True(t, resp.Data.HasCustomContent)
				require.Equal(t, "## Retained custom content", resp.Data.Content)
				require.Len(t, resp.Data.Chapters, 1)
			} else {
				require.Equal(t, service.GuideDisplayModeBundled, resp.Data.DisplayMode)
				require.False(t, resp.Data.HasCustomContent)
				require.Empty(t, resp.Data.Content)
				require.Empty(t, resp.Data.Chapters)
			}
			require.Equal(t, "## Retained custom content", repo.values[service.SettingKeyGuideContent])
		})
	}
}
