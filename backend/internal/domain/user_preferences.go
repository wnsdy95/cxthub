package domain

import "strings"

type UserPreferencesPatch struct {
	Nickname *string
	Avatar   *string
	Locale   *string
	// ShowTokenActivity says whether other viewers see the user's token
	// activity.
	ShowTokenActivity *bool
	// ShowComputerName says whether other readers are told the names of the
	// user's computers.
	ShowComputerName *bool
	// MarketingConsent gives the consent to advertising by e-mail or takes it
	// back. The store keeps it beside the user, not in it (MarketingConsent).
	MarketingConsent *bool
}

func ApplyUserPreferences(user User, patch UserPreferencesPatch) (User, error) {
	if patch.Nickname != nil {
		user.Nickname = strings.TrimSpace(*patch.Nickname)
	}
	if patch.Avatar != nil {
		user.Avatar = strings.TrimSpace(*patch.Avatar)
		if err := ValidateAvatarDataURL(user.Avatar); err != nil {
			return User{}, err
		}
	}
	if patch.Locale != nil {
		locale := strings.TrimSpace(*patch.Locale)
		if locale != "" && locale != "ko" && locale != "en" {
			return User{}, ErrValidation
		}
		user.Locale = locale
	}
	if patch.ShowTokenActivity != nil {
		shown := *patch.ShowTokenActivity
		user.ShowTokenActivity = &shown
	}
	if patch.ShowComputerName != nil {
		shown := *patch.ShowComputerName
		user.ShowComputerName = &shown
	}
	if err := ValidateUserRecord(user); err != nil {
		return User{}, err
	}
	return user, nil
}
