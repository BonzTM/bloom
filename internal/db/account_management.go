package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// CreateManagedAccount creates a local account with its first roles.
func (s *authorityStore) CreateManagedAccount(
	ctx context.Context, actorID string, account core.Account, roleIDs []string,
) ([]core.Role, error) {
	if !core.ValidID(account.ID) || account.PasswordHash == nil || len(roleIDs) > core.MaxManualAccountRoles {
		return nil, fmt.Errorf("create managed account: %w", core.ErrInvalidArgument)
	}
	roles := make([]core.Role, 0, len(roleIDs))
	err := s.run(ctx, func(q authorityQueries) error {
		actor, err := loadActor(ctx, q, actorID, core.PermissionUsersManage)
		if err != nil {
			return err
		}
		if err = q.createAccount(ctx, account); err != nil {
			return fmt.Errorf("create managed account: %w", err)
		}
		// The creator chose the username. Matching it would give the account that
		// person's data, which only someone who may read it can hand out.
		account.NeverMatchUsername = core.AuthorizeMediaDataGrant(actor) != nil
		if err = q.setAccountOrigin(ctx, account); err != nil {
			return fmt.Errorf("record managed account origin: %w", err)
		}
		for _, roleID := range roleIDs {
			role, err := loadAssignment(ctx, q, actorID, account.ID, roleID)
			if err != nil {
				return err
			}
			if _, err := assignManualRole(ctx, q, account.ID, roleID); err != nil {
				return err
			}
			roles = append(roles, role)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return roles, nil
}

// SetAccountDisabled disables or enables an account. Both directions end every
// session the account had, so enabling never revives an old browser. Enabling an
// account that is enabled changes nothing. Its API keys stay: like the password, they
// are refused only while the account is disabled.
func (s *authorityStore) SetAccountDisabled(ctx context.Context, actorID, accountID string, disabled bool) error {
	return s.changeAccount(ctx, actorID, accountID, func(q authorityQueries) error {
		account, err := q.account(ctx, accountID)
		if err != nil || !disabled && !account.Disabled {
			return err
		}
		rows, err := q.setAccountDisabled(ctx, accountID, disabled)
		if err = requireOneRow(rows, err, "set account disabled"); err != nil {
			return err
		}
		return q.deleteAccountSessions(ctx, accountID)
	})
}

// SetAccountDiscordID changes where the shared Discord channel can mention an
// account. An operator may set their own, and nobody's who holds more permissions.
func (s *authorityStore) SetAccountDiscordID(
	ctx context.Context, actorID, accountID, discordID string, at time.Time,
) error {
	if !core.ValidID(accountID) || at.IsZero() || (discordID != "" && !core.ValidDiscordID(discordID)) {
		return core.ErrInvalidArgument
	}
	return s.run(ctx, func(q authorityQueries) error {
		actor, err := loadActor(ctx, q, actorID, core.PermissionUsersManage)
		if err != nil {
			return err
		}
		if err = authorizeTarget(ctx, q, actor, accountID); err != nil {
			return err
		}
		rows, err := q.setDiscordID(ctx, accountID, discordID, at)
		return requireOneRow(rows, err, "set account Discord ID")
	})
}

// DeleteAccount deletes an account that no request, invite, or import names.
func (s *authorityStore) DeleteAccount(ctx context.Context, actorID, accountID string) error {
	return s.changeAccount(ctx, actorID, accountID, func(q authorityQueries) error {
		rows, err := q.deleteAccount(ctx, accountID)
		if errors.Is(err, errAuthorityForeignKey) {
			return core.ErrAccountHasHistory
		}
		if err = requireOneRow(rows, err, "delete account"); err != nil {
			return err
		}
		return q.deleteAccountSessions(ctx, accountID)
	})
}

func (s *authorityStore) changeAccount(
	ctx context.Context, actorID, accountID string, change func(authorityQueries) error,
) error {
	if !core.ValidID(accountID) {
		return core.ErrInvalidArgument
	}
	if actorID == accountID {
		return core.ErrOwnAccount
	}
	return s.run(ctx, func(q authorityQueries) error {
		actor, err := loadActor(ctx, q, actorID, core.PermissionUsersManage)
		if err != nil {
			return err
		}
		if err := authorizeTarget(ctx, q, actor, accountID); err != nil {
			return err
		}
		return s.keepingRoleAdministrator(ctx, q, func() error { return change(q) })
	})
}
