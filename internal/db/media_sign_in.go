package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// ListMediaServerSignIns returns the servers that offer sign-in.
func (s *authorityStore) ListMediaServerSignIns(ctx context.Context) ([]core.MediaSignInServer, error) {
	servers, err := s.read.signInServers(ctx, core.MaxMediaSignInServers)
	if err != nil {
		return nil, fmt.Errorf("list media-server sign-ins: %w", err)
	}
	return servers, nil
}

// GetMediaServerSignIn returns one server's sign-in configuration.
func (s *authorityStore) GetMediaServerSignIn(ctx context.Context, serverID string) (core.MediaServerSignIn, error) {
	if !core.ValidID(serverID) {
		return core.MediaServerSignIn{}, core.ErrInvalidArgument
	}
	return s.read.signInSettings(ctx, serverID)
}

// SetMediaServerSignIn replaces one server's sign-in configuration. New accounts
// receive the default role, so choosing it is a grant.
func (s *authorityStore) SetMediaServerSignIn(
	ctx context.Context, actorID string, change core.MediaServerSignInChange,
) (core.MediaServerSignIn, error) {
	if !core.ValidID(change.MediaServerID) || change.Now.IsZero() ||
		change.DefaultRoleID != "" && !core.ValidID(change.DefaultRoleID) {
		return core.MediaServerSignIn{}, core.ErrInvalidArgument
	}
	var result core.MediaServerSignIn
	err := s.run(ctx, func(q authorityQueries) error {
		actor, err := loadActor(ctx, q, actorID, core.PermissionAdminSettings)
		if err != nil {
			return err
		}
		current, err := q.signInSettings(ctx, change.MediaServerID)
		if err != nil {
			return err
		}
		if change.MatchUsernames && !current.MatchUsernames {
			if err = core.AuthorizeMediaDataGrant(actor); err != nil {
				return err
			}
		}
		if err = authorizeDefaultRole(ctx, q, actor, current, change); err != nil {
			return err
		}
		err = s.keepingRoleAdministrator(ctx, q, func() error {
			rows, updateErr := q.setSignInSettings(ctx, change)
			return requireOneRow(rows, updateErr, "update media-server sign-in")
		})
		if err != nil {
			return err
		}
		result, err = q.signInSettings(ctx, change.MediaServerID)
		return err
	})
	return result, err
}

func authorizeDefaultRole(
	ctx context.Context, q authorityQueries, actor core.Authority,
	current core.MediaServerSignIn, change core.MediaServerSignInChange,
) error {
	if change.DefaultRoleID == "" {
		return nil
	}
	if !change.Enabled && current.DefaultRoleID == change.DefaultRoleID {
		return nil
	}
	role, err := q.role(ctx, change.DefaultRoleID)
	if errors.Is(err, core.ErrNotFound) {
		return &core.InvalidArgumentError{Field: "default_role_id", Code: "not_found", Message: "the role does not exist"}
	}
	if err != nil {
		return err
	}
	return core.AuthorizeGrant(actor, role.Permissions)
}

// SignInMediaUser resolves a verified media user to its linked account, or
// creates an account when no Bloom account has the username.
func (s *authorityStore) SignInMediaUser(
	ctx context.Context, user core.VerifiedMediaUser,
) (core.MediaUserSignInResult, error) {
	if !user.Valid() {
		return core.MediaUserSignInResult{}, fmt.Errorf("media-server sign-in: %w", core.ErrInvalidArgument)
	}
	var result core.MediaUserSignInResult
	var refusal error
	err := s.run(ctx, func(q authorityQueries) error {
		settings, err := q.signInSettings(ctx, user.MediaServerID)
		if err != nil {
			return err
		}
		if !settings.Enabled {
			return core.ErrMediaSignInDisabled
		}
		if settings.Epoch != user.Epoch {
			return core.ErrMediaSignInChanged
		}
		account, link, err := q.mediaUserAccount(ctx, user.MediaServerID, user.User.ID)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return err
		}
		if err == nil && !link.YieldsToProof() {
			result = core.MediaUserSignInResult{Account: account, Epoch: link.SignInEpoch}
			if err = core.AuthorizeLinkedMediaSignIn(account, link); err != nil {
				return err
			}
			return confirmUnlessChanging(ctx, q, user.MediaServerID, user.User.ID, user.Now)
		}
		if err == nil {
			if err = displaceLinks(ctx, q, provenLink("", user, core.AccountMediaUserSourceMatch)); err != nil {
				return err
			}
		}
		username, err := planMediaAccount(ctx, q, settings, user)
		if errors.Is(err, core.ErrMediaAccountConflict) || errors.Is(err, core.ErrMediaSignInProvisioningDisabled) {
			// The person proved the password, so the unproven link goes even though
			// they get no account. The transaction commits that.
			refusal = err
			return nil
		}
		if err != nil {
			return err
		}
		result, err = provisionMediaUser(ctx, q, settings, user, username)
		return err
	})
	if err = errors.Join(err, refusal); err != nil {
		return core.MediaUserSignInResult{}, err
	}
	return result, nil
}

// displaceLinks deletes other accounts' links to the media user of link. Those
// accounts are never matched to a user of that server by username again.
func displaceLinks(ctx context.Context, q authorityQueries, link core.AccountMediaUser) error {
	if err := q.blockOtherMatches(ctx, link); err != nil {
		return fmt.Errorf("block username matches: %w", err)
	}
	if err := q.deleteMediaUserLink(ctx, link.MediaServerID, link.MediaUserID); err != nil {
		return fmt.Errorf("drop unproven media link: %w", err)
	}
	return nil
}

// planMediaAccount decides, without writing, whether the media user gets an
// account and under which username.
func planMediaAccount(
	ctx context.Context, q authorityQueries, settings core.MediaServerSignIn, user core.VerifiedMediaUser,
) (string, error) {
	username, err := availableMediaUsername(ctx, q, user)
	if err != nil {
		return "", err
	}
	if settings.DefaultRole == "" {
		return "", core.ErrMediaSignInProvisioningDisabled
	}
	return username, nil
}

func provisionMediaUser(
	ctx context.Context, q authorityQueries, settings core.MediaServerSignIn,
	user core.VerifiedMediaUser, username string,
) (core.MediaUserSignInResult, error) {
	id, err := core.NewID()
	if err != nil {
		return core.MediaUserSignInResult{}, err
	}
	account := core.Account{ID: id, Username: username, CreatedAt: core.NormalizeTime(user.Now)}
	err = q.createAccount(ctx, account)
	if errors.Is(err, core.ErrAlreadyExists) {
		return core.MediaUserSignInResult{}, core.ErrMediaAccountConflict
	}
	if err != nil {
		return core.MediaUserSignInResult{}, fmt.Errorf("create account for media user: %w", err)
	}
	rows, err := q.assignManualRole(ctx, id, settings.DefaultRoleID)
	if err = requireOneRow(rows, err, "assign default role to media user"); err != nil {
		return core.MediaUserSignInResult{}, err
	}
	account.CreatedByMediaSignIn, account.NeverMatchUsername = true, true
	if err = q.setAccountOrigin(ctx, account); err != nil {
		return core.MediaUserSignInResult{}, fmt.Errorf("record media sign-in account origin: %w", err)
	}
	link := provenLink(id, user, core.AccountMediaUserSourceMatch)
	if err = q.authorizeLink(ctx, link); err != nil {
		return core.MediaUserSignInResult{}, fmt.Errorf("link media user to new account: %w", err)
	}
	if err = refuseWhileChanging(ctx, q, link); err != nil {
		return core.MediaUserSignInResult{}, err
	}
	return core.MediaUserSignInResult{Account: account, Provisioned: true, Role: settings.DefaultRole}, nil
}

// availableMediaUsername picks the username of a new account. A name that an
// account of another origin uses is refused, because its holder is probably the
// same person and must link instead. An account that a sign-in on another server
// created belongs to someone who is known only by an equal name, so the newcomer
// gets a username of their own.
func availableMediaUsername(ctx context.Context, q authorityQueries, user core.VerifiedMediaUser) (string, error) {
	identity := user.MediaServerID + "\x00" + user.User.ID
	username, err := core.MediaUsername(user.User.Name, identity)
	if err != nil {
		return "", fmt.Errorf("derive username for media user: %w", err)
	}
	holder, err := q.accountByUsername(ctx, username)
	if errors.Is(err, core.ErrNotFound) {
		return username, nil
	}
	if err != nil {
		return "", fmt.Errorf("check media username: %w", err)
	}
	if !holder.CreatedByMediaSignIn {
		return "", core.ErrMediaAccountConflict
	}
	username, err = core.SuffixedMediaUsername(user.User.Name, identity)
	if err != nil {
		return "", fmt.Errorf("derive particular username for media user: %w", err)
	}
	return username, nil
}

func provenLink(accountID string, user core.VerifiedMediaUser, source core.AccountMediaUserSource) core.AccountMediaUser {
	now := core.NormalizeTime(user.Now)
	return core.AccountMediaUser{
		AccountID: accountID, MediaServerID: user.MediaServerID, MediaUserID: user.User.ID,
		Username: user.User.Name, Source: source, CreatedAt: now, UpdatedAt: now,
	}
}

// LinkMediaUser links a media user to an account whose holder proved the
// media-server password.
func (s *authorityStore) LinkMediaUser(ctx context.Context, holder core.SessionProof, user core.VerifiedMediaUser) error {
	accountID := holder.AccountID
	if !core.ValidID(accountID) || !user.Valid() {
		return fmt.Errorf("link media user: %w", core.ErrInvalidArgument)
	}
	return s.run(ctx, func(q authorityQueries) error {
		if _, err := proveSession(ctx, q, holder); err != nil {
			return err
		}
		settings, err := q.signInSettings(ctx, user.MediaServerID)
		if err != nil {
			return fmt.Errorf("load media-server sign-in: %w", err)
		}
		if settings.Epoch != user.Epoch {
			return core.ErrMediaSignInChanged
		}
		own, err := optionalLink(q.accountMediaLink(ctx, accountID, user.MediaServerID))
		if err != nil {
			return fmt.Errorf("load account media link: %w", err)
		}
		current, link, err := q.mediaUserAccount(ctx, user.MediaServerID, user.User.ID)
		other, err := optionalLink(link, err)
		if err != nil {
			return fmt.Errorf("load media user holder: %w", err)
		}
		if current.ID == accountID {
			other = nil
		}
		if err = core.AuthorizeMediaLink(own, other, user.User.ID); err != nil {
			return err
		}
		if other != nil {
			if err = displaceLinks(ctx, q, provenLink(accountID, user, core.AccountMediaUserSourceMatch)); err != nil {
				return err
			}
		}
		source := core.AccountMediaUserSourceMatch
		if own != nil && own.MediaUserID == user.User.ID {
			source = own.Source
		}
		if err = replaceLink(ctx, q, provenLink(accountID, user, source)); err != nil {
			return err
		}
		return confirmUnlessChanging(ctx, q, user.MediaServerID, user.User.ID, user.Now)
	})
}

func optionalLink(link core.AccountMediaUser, err error) (*core.AccountMediaUser, error) {
	if errors.Is(err, core.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &link, nil
}
