package notify

import (
	"strings"
)

// Text is what channels without a service worker show: the server localises the alert itself. It must stay in
// step with the push.* keys of locales/{en,fr}/web.json (messages_test.go checks it); params are only names the
// User already sees, never amounts.
var texts = map[string]map[Kind][2]string{
	"en": {
		KindTest:          {"Budgestify", "Notifications work on this channel."},
		KindDue:           {"Due: {name}", "{name} is due ({date})."},
		KindOverdue:       {"Overdue: {name}", "{name} ({date}) has not been paid yet."},
		KindCapOver:       {"Cap over: {category}", "Spending in {category} is over its Cap for {month}."},
		KindCoherence:     {"Caps to check: {category}", "The Caps of the subcategories of {category} add up to more than its own Cap."},
		KindCapNear:       {"Cap almost reached: {category}", "Spending in {category} is at 80% of its Cap or more, with {days} days left in the month."},
		KindConnection:    {"{bank} needs you", "{bank} no longer updates your accounts. Open the app to fix it."},
		KindConnectionMap: {"{bank} has a new account", "A new account at {bank} waits: say where it goes, or ignore it."},
		KindAppSession:    {"New login: {device}", "{device} logged in to your account on {time}. If it was not you, end that session and change your password."},
		KindPasswordReset: {"Password reset", "An Admin made a link to change your password on {time}. If you did not ask for it, talk to them."},
		KindSummary:       {"Budgestify", "{count} new alerts: open the app to see them."},
	},
	"fr": {
		KindTest:          {"Budgestify", "Les notifications fonctionnent sur ce canal."},
		KindDue:           {"À payer : {name}", "{name} arrive à échéance ({date})."},
		KindOverdue:       {"En retard : {name}", "{name} ({date}) n’est pas encore payé."},
		KindCapOver:       {"Plafond dépassé : {category}", "Les dépenses de {category} dépassent leur plafond pour {month}."},
		KindCoherence:     {"Plafonds à vérifier : {category}", "Les plafonds des sous-catégories de {category} dépassent son propre plafond."},
		KindCapNear:       {"Plafond presque atteint : {category}", "Les dépenses de {category} sont à 80 % de leur plafond ou plus, et il reste {days} jours dans le mois."},
		KindConnection:    {"{bank} a besoin de toi", "{bank} ne met plus tes comptes à jour. Ouvre l’app pour réparer."},
		KindConnectionMap: {"{bank} a un nouveau compte", "Un nouveau compte chez {bank} attend : dis où il va, ou ignore-le."},
		KindAppSession:    {"Nouvelle connexion : {device}", "{device} s’est connecté à ton compte le {time}. Si ce n’était pas toi, ferme cette session et change ton mot de passe."},
		KindPasswordReset: {"Mot de passe réinitialisé", "Un administrateur a créé un lien pour changer ton mot de passe le {time}. Si tu ne l’as pas demandé, parle-lui."},
		KindSummary:       {"Budgestify", "{count} nouvelles alertes : ouvre l’app pour les voir."},
	},
}

// Text renders an alert's title and body in locale ("fr…" is French, anything else English).
func Text(kind Kind, params map[string]string, locale string) (title, body string) {
	lang := "en"
	if strings.HasPrefix(strings.ToLower(locale), "fr") {
		lang = "fr"
	}
	t, ok := texts[lang][kind]
	if !ok {
		t = texts[lang][KindSummary]
	}
	pairs := make([]string, 0, 2*len(params))
	for k, v := range params {
		pairs = append(pairs, "{"+k+"}", v)
	}
	fill := strings.NewReplacer(pairs...) // one pass: a name that looks like a parameter stays as it is
	return fill.Replace(t[0]), fill.Replace(t[1])
}
