package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type defaultSignupAPIKeyRepoStub struct {
	APIKeyRepository
	created []SignupAPIKeyCreate
	err     error
}

func (s *defaultSignupAPIKeyRepoStub) CreateSignupAPIKeys(_ context.Context, keys []SignupAPIKeyCreate) error {
	if s.err != nil {
		return s.err
	}
	for _, item := range keys {
		key := *item.Key
		s.created = append(s.created, SignupAPIKeyCreate{Key: &key, GrantExclusiveGroup: item.GrantExclusiveGroup})
	}
	return nil
}

type defaultSignupGroupRepoStub struct {
	GroupRepository
	groups []Group
	err    error
}

func (s *defaultSignupGroupRepoStub) ListActive(context.Context) ([]Group, error) {
	return s.groups, s.err
}

type signupAPIKeyProvisionerSpy struct {
	userIDs  []int64
	groupIDs []int64
	err      error
}

func (s *signupAPIKeyProvisionerSpy) ProvisionDefaultSignupAPIKeys(_ context.Context, userID int64, ids []int64) error {
	s.userIDs = append(s.userIDs, userID)
	s.groupIDs = ids
	return s.err
}

type signupKeySettingsStub struct {
	SettingRepository
	values map[string]string
}

func (s signupKeySettingsStub) GetMultiple(context.Context, []string) (map[string]string, error) {
	return s.values, nil
}

func signupKeySettings(enabled, ids string) *SettingService {
	return NewSettingService(signupKeySettingsStub{values: map[string]string{
		SettingKeySignupAPIKeyEnabled:  enabled,
		SettingKeySignupAPIKeyGroupIDs: ids,
	}}, nil)
}

func TestPostAuthUserBootstrapProvisionsDefaultSignupAPIKey(t *testing.T) {
	spy := &signupAPIKeyProvisionerSpy{}
	auth := &AuthService{settingService: signupKeySettings("true", "[42,42,73]")}
	auth.SetSignupAPIKeyProvisioner(spy)

	auth.postAuthUserBootstrap(context.Background(), &User{ID: 42}, "email", false)

	if len(spy.userIDs) != 1 || spy.userIDs[0] != 42 {
		t.Fatalf("provisioner user IDs = %v, want [42]", spy.userIDs)
	}
	require.Equal(t, []int64{42, 73}, spy.groupIDs)
}

func TestPostAuthUserBootstrapSkipsUnconfiguredSignupKeys(t *testing.T) {
	for name, settings := range map[string]*SettingService{
		"no service":     nil,
		"existing site":  NewSettingService(signupKeySettingsStub{}, nil),
		"disabled":       signupKeySettings("false", "[42]"),
		"no selection":   signupKeySettings("true", "[]"),
		"missing groups": signupKeySettings("true", ""),
		"malformed":      signupKeySettings("true", "[42,"),
		"invalid IDs":    signupKeySettings("true", "[0,-1]"),
	} {
		t.Run(name, func(t *testing.T) {
			spy := &signupAPIKeyProvisionerSpy{}
			auth := &AuthService{settingService: settings, signupAPIKeyProvisioner: spy}
			auth.postAuthUserBootstrap(context.Background(), &User{ID: 100}, "email", false)
			require.Empty(t, spy.userIDs)
		})
	}
}

func TestPostAuthUserBootstrapSkipsInvalidUser(t *testing.T) {
	spy := &signupAPIKeyProvisionerSpy{}
	auth := &AuthService{settingService: signupKeySettings("true", "[42]"), signupAPIKeyProvisioner: spy}

	auth.postAuthUserBootstrap(context.Background(), &User{ID: 0}, "email", false)

	if len(spy.userIDs) != 0 {
		t.Fatalf("provisioner called for invalid user: %v", spy.userIDs)
	}
}

func signupGPTGroups() []Group {
	return []Group{
		{ID: 7, Name: "GPT-PRO", Platform: PlatformOpenAI, Status: StatusActive},
		{ID: 42, Name: "Custom group", Platform: PlatformOpenAI, Status: StatusActive, IsExclusive: true},
		{ID: 43, Name: "Starter", Platform: PlatformAnthropic, Status: StatusActive},
	}
}

func TestProvisionDefaultSignupAPIKeysUsesSelectedActiveGroups(t *testing.T) {
	groupRepo := &defaultSignupGroupRepoStub{groups: signupGPTGroups()}
	keyRepo := &defaultSignupAPIKeyRepoStub{}
	apiKeys := &APIKeyService{apiKeyRepo: keyRepo, groupRepo: groupRepo}

	require.NoError(t, apiKeys.ProvisionDefaultSignupAPIKeys(context.Background(), 99, []int64{42, 43, 42, 999}))
	require.Len(t, keyRepo.created, 2)
	for i, want := range []struct {
		name      string
		groupID   int64
		exclusive bool
	}{
		{"Custom group", 42, true}, {"Starter", 43, false},
	} {
		item := keyRepo.created[i]
		require.Equal(t, int64(99), item.Key.UserID)
		require.Equal(t, want.name, item.Key.Name)
		require.NotNil(t, item.Key.GroupID)
		require.Equal(t, want.groupID, *item.Key.GroupID)
		require.Equal(t, StatusActive, item.Key.Status)
		require.Equal(t, want.exclusive, item.GrantExclusiveGroup)
		require.True(t, strings.HasPrefix(item.Key.Key, "sk-"))
		require.Len(t, item.Key.Key, 67)
	}
	require.NotEqual(t, keyRepo.created[0].Key.Key, keyRepo.created[1].Key.Key)
}

func TestProvisionDefaultSignupAPIKeysSkipsRetiredGroups(t *testing.T) {
	groups := &defaultSignupGroupRepoStub{groups: signupGPTGroups()}
	groups.groups[1].Name = "Renamed"
	groups.groups[2].Status = StatusDisabled
	groups.groups[0].Name = groups.groups[2].Name
	keys := &defaultSignupAPIKeyRepoStub{err: errors.New("unexpected insert")}
	svc := &APIKeyService{apiKeyRepo: keys, groupRepo: groups}
	ctx := context.Background()
	require.NoError(t, svc.ProvisionDefaultSignupAPIKeys(ctx, 99, []int64{43, 999}))
	keys.err = nil
	require.NoError(t, svc.ProvisionDefaultSignupAPIKeys(ctx, 99, []int64{42, 43}))
	require.Len(t, keys.created, 1)
	require.Equal(t, "Renamed", keys.created[0].Key.Name)
	require.Equal(t, int64(42), *keys.created[0].Key.GroupID)
	groups.err = errors.New("test group lookup failed")
	require.NoError(t, svc.ProvisionDefaultSignupAPIKeys(ctx, 99, nil))
	require.ErrorIs(t, svc.ProvisionDefaultSignupAPIKeys(ctx, 99, []int64{42}), groups.err)
	require.Len(t, keys.created, 1)
}

func TestProvisionDefaultSignupAPIKeySubscriptionDoesNotGrantExclusiveAccess(t *testing.T) {
	groups := &defaultSignupGroupRepoStub{groups: signupGPTGroups()}
	groups.groups[1].SubscriptionType = SubscriptionTypeSubscription
	keys := &defaultSignupAPIKeyRepoStub{}
	svc := &APIKeyService{apiKeyRepo: keys, groupRepo: groups}
	require.NoError(t, svc.ProvisionDefaultSignupAPIKeys(context.Background(), 99, []int64{42, 43}))
	require.Len(t, keys.created, 2)
	require.False(t, keys.created[0].GrantExclusiveGroup)
}

func TestProvisionDefaultSignupAPIKeyPropagatesBatchFailure(t *testing.T) {
	keys := &defaultSignupAPIKeyRepoStub{err: errors.New("test key transaction failed")}
	svc := &APIKeyService{apiKeyRepo: keys, groupRepo: &defaultSignupGroupRepoStub{groups: signupGPTGroups()}}
	require.ErrorContains(t, svc.ProvisionDefaultSignupAPIKeys(context.Background(), 99, []int64{42, 43}), "test key transaction failed")
	require.Empty(t, keys.created)
}

func TestPostAuthUserBootstrapCreatesTwoDefaultKeys(t *testing.T) {
	for _, source := range []string{"email", "linuxdo", "oidc", "wechat", "github", "google", "dingtalk"} {
		t.Run(source, func(t *testing.T) {
			keys := &defaultSignupAPIKeyRepoStub{}
			auth := &AuthService{settingService: signupKeySettings("true", "[42,43]"), signupAPIKeyProvisioner: &APIKeyService{apiKeyRepo: keys, groupRepo: &defaultSignupGroupRepoStub{groups: signupGPTGroups()}}}
			auth.postAuthUserBootstrap(context.Background(), &User{ID: 42}, source, false)
			require.Len(t, keys.created, 2)
			require.Equal(t, "Custom group", keys.created[0].Key.Name)
			require.Equal(t, "Starter", keys.created[1].Key.Name)
		})
	}
}
