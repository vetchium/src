import type { LocaleResource } from "./en";

export const de = {
  aiUsage: {
    title: "KI-Nutzung von Orgs",
    scope:
      "Jeweils eine Org dieser Instanz. Das Öffnen einer Eingabe und Antwort wird unter Ihrem Namen im Audit-Protokoll festgehalten.",
    orgDomain: "Org-Domäne",
    invalidDomain: "Geben Sie die genaue Domäne der Org ein.",
    prompt: "Geben Sie eine Org-Domäne ein, um ihre KI-Nutzung zu prüfen.",
    orgNotFound: "Keine Org dieser Instanz besitzt diese Domäne.",
    empty: "Diese Org hat keine KI-Nutzung.",
    when: "Zeitpunkt",
    operation: "Funktion",
    model: "Modell",
    user: "Org-Benutzer",
    outcome: "Ergebnis",
    credits: "Guthaben",
    text: "Eingabe und Antwort",
    view: "Ansehen",
    deleted: "Gelöscht",
    textTitle: "Eingabe und Antwort",
    textUnavailable: "Diese Eingabe und Antwort werden nicht mehr aufbewahrt.",
    textExpires: "Aufbewahrt bis {{date}}.",
    roles: {
      system: "Anweisungen",
      user: "Anfrage",
    },
    answer: "Antwort",
    noAnswer: "Das Modell hat nicht geantwortet.",
  },
  auditLogs: {
    title: "Auditprotokoll",
    scope:
      "Nur Hub- und Org-Ereignisse dieser Instanz. Alle Identitätsfilter müssen übereinstimmen.",
    timezone:
      "Datum und Uhrzeit verwenden die Browser-Zeitzone: {{timezone}}. Der Zeitraum darf höchstens 31 verstrichene Tage umfassen.",
    hubHandle: "Hub-Kennung",
    hubEmail: "Hub-Konto-E-Mail",
    orgDomain: "Org-Domäne",
    orgUserEmail: "Org-Benutzer-E-Mail",
    start: "Startdatum und Uhrzeit",
    end: "Enddatum und Uhrzeit",
    search: "Suchen",
    identityRequired: "Mindestens eine Hub- oder Org-Identität eingeben.",
    invalidIdentity:
      "Eine gültige, genaue Kennung, E-Mail-Adresse oder Domäne eingeben.",
    invalidDates: "Einen aufsteigenden Zeitraum von höchstens 31 Tagen wählen.",
    time: "Zeit",
    action: "Aktion",
    entity: "Betroffene Entität",
    actor: "Akteur",
    source: "Quelle",
    empty: "Keine passenden Ereignisse.",
    prompt: "Identität und Zeitraum eingeben, um Ereignisse anzuzeigen.",
    details: "Ereignisdetails",
    collapse: "Details zuklappen",
    noDetails: "Keine weiteren anzeigbaren Details.",
  },
  moderation: {
    title: "Moderation",
    openCount_one: "{{count}} offener Fall",
    openCount_other: "{{count}} offene Fälle",
    openCase: {
      label: "Link, Handle oder Org-Domäne",
      action: "Fall öffnen",
      needs: "Erfordert die Berechtigung {{first}} oder {{second}}.",
    },
    filters: {
      state: "Stand des Falls",
      type: "Art des Eintrags",
      status: "Status des Eintrags",
      reason: "Grund",
      allStates: "Offen und abgeschlossen",
      anyType: "Jede Art",
      anyStatus: "Jeder Status",
      anyReason: "Jeder Grund",
    },
    columns: {
      item: "Eintrag",
      status: "Status",
      reports: "Meldungen",
      reasons: "Gründe",
      activity: "Letzte Aktivität",
    },
    reportCount: "{{open}} offen von {{total}}",
    empty: "Keine offenen Fälle.",
    emptyFiltered: "Keine Fälle passen zu diesen Filtern.",
    firstPage: "Erste Seite",
    types: {
      post: "Beitrag",
      reply: "Antwort",
      article: "Artikel",
      opening: "Stellenanzeige",
      hub_user: "Hub-Nutzer",
      org: "Organisation",
    },
    states: { open: "Offen", closed: "Abgeschlossen" },
    statuses: {
      visible: "Sichtbar",
      hidden: "Ausgeblendet",
      deleted: "Gelöscht",
      suspended: "Gesperrt",
    },
    accountStates: {
      active: "Aktiv",
      disabled: "Gesperrt",
      suspended: "Domäne verloren",
      admin_suspended: "Gesperrt",
    },
    reportStates: {
      open: "Offen",
      dismissed: "Verworfen",
      actioned: "Maßnahme ergriffen",
    },
    reasonGroups: {
      spam_and_deception: "Spam und Täuschung",
      harm_to_people: "Schaden für Menschen",
      platform_rules: "Regeln der Plattform",
      legal: "Rechtliches",
      other: "Sonstiges",
    },
    reasons: {
      V101: "Spam",
      V102: "Betrug oder Täuschung",
      V103: "Falsche Informationen",
      V104: "Identitätsmissbrauch",
      V201: "Belästigung oder Hass",
      V202: "Gewalt oder Drohungen",
      V203: "Sexuelle Inhalte",
      V204: "Diskriminierung",
      V205: "Private Daten einer anderen Person",
      V301: "Politische Inhalte",
      V302: "Passt nicht in ein berufliches Netzwerk",
      V303: "Wiederholte Verstöße",
      V401: "Rechtswidrige Inhalte",
      V402: "Anordnung eines Gerichts oder einer Behörde",
      V403: "Urheber- oder Markenrecht",
      V901: "Sonstiges",
    },
    case: {
      notFound: "Diesen Fall gibt es nicht.",
      reports: "Meldungen",
      noReports: "Keine Meldungen.",
      decisions: "Entscheidungen",
      noDecisions: "Noch keine Entscheidungen.",
      openedAt: "Fall geöffnet",
      lastActivity: "Letzte Aktivität",
      created: "Erstellt am {{date}}",
      wordsRemoved:
        "Die Person, die den Eintrag verfasst hat, hat ihn entfernt.",
      deleted: "Die Administration hat diesen Eintrag gelöscht.",
      handle: "Handle",
      domain: "Domäne",
      accountState: "Konto",
      plan: "Tarif",
      reportedBy: "Gemeldet von {{handle}}",
      authorText: "Text an die verfassende Person",
      internalNote: "Interne Notiz",
      authorNotified: "Benachrichtigt",
      needs: "Erfordert die Berechtigung {{permission}}.",
    },
    actions: {
      dismiss_reports: "Meldungen verwerfen",
      hide: "Ausblenden",
      restore: "Wiederherstellen",
      delete: "Löschen",
      suspend: "Sperren",
      reinstate: "Entsperren",
    },
    decided: {
      dismiss_reports: "Meldungen verworfen",
      hide: "Ausgeblendet",
      restore: "Wiederhergestellt",
      delete: "Gelöscht",
      suspend: "Gesperrt",
      reinstate: "Entsperrt",
    },
    dialog: {
      reason: "Grund",
      authorText: "Text an die verfassende Person",
      internalNote: "Interne Notiz",
      notify: "Verfassende Person benachrichtigen",
      reasonRequired: "Wählen Sie einen Grund.",
      authorTextRequired:
        "Beim Grund Sonstiges ist ein Text an die verfassende Person nötig.",
      tooLong: "Höchstens {{max}} Zeichen.",
      done: "Entscheidung gespeichert.",
    },
    consequences: {
      dismiss_reports:
        "Die offenen Meldungen werden geschlossen. Der Eintrag bleibt unverändert, und niemand wird benachrichtigt.",
      hide: "Andere sehen den Eintrag nicht, bis er wiederhergestellt wird. Die verfassende Person sieht ihn weiter, mit Ihrem Grund.",
      hideOpening:
        "Bewerbende sehen diese Stellenanzeige nicht mehr, und die Einstellung ruht, bis sie wiederhergestellt wird.",
      restore: "Andere sehen den Eintrag wieder.",
      restoreOpening:
        "Bewerbende sehen diese Stellenanzeige wieder, und die Einstellung läuft weiter.",
      delete:
        "Der Text wird endgültig entfernt. Das lässt sich nicht rückgängig machen.",
      deleteOpening:
        "Die Stellenanzeige wird geschlossen, ihr Text entfernt, und ihre offenen Bewerbungen enden. Das lässt sich nicht rückgängig machen.",
      suspendHubUser:
        "Die Person wird abgemeldet, und nichts von ihr wird mehr angezeigt. Ihre offenen Bewerbungen werden endgültig zurückgezogen.",
      suspendOrg:
        "Alle Benutzer der Organisation werden abgemeldet. Ihre Seite, Stellenanzeigen und Angebote werden ausgeblendet.",
      reinstateHubUser:
        "Die Person kann sich wieder anmelden. Zurückgezogene Bewerbungen bleiben zurückgezogen.",
      reinstateOrg:
        "Ihre Benutzer können sich wieder anmelden. Die Organisation erscheint wieder, wenn ihre Domäne noch bestätigt ist.",
    },
    errors: {
      versionConflict:
        "Der Fall hat sich geändert, seit Sie ihn geöffnet haben. Prüfen Sie ihn erneut, bevor Sie entscheiden.",
      stateConflict:
        "Der Eintrag ist nicht mehr in dem Zustand, den diese Aktion braucht. Vielleicht wurde er entfernt.",
      permissionLost: "Sie haben die Berechtigung für diese Aktion nicht mehr.",
      targetNotFound:
        "Zu dieser Angabe gibt es hier nichts. Ein anderer Mandant kann den Eintrag haben.",
      invalidReference:
        "Geben Sie einen Link, Handle oder eine Org-Domäne ein.",
    },
    article: {
      footnotes: "Fußnoten",
      footnoteBack: "Zurück zu Verweis {{reference}}",
      taskDone: "Erledigt",
      taskOpen: "Offen",
      imageDeleted: "Bild gelöscht",
      diagram: "Diagramm",
    },
    opening: {
      description: "Beschreibung",
      details: "Details",
      language: "Sprache",
      country: "Beschäftigungsland",
      workArrangement: "Arbeitsmodell",
      locationDetails: "Standortdetails",
      remoteEligibility: "Remote-Berechtigung",
      employmentType: "Beschäftigungsart",
      positions: "Stellen",
      experienceYears: "Erfahrung in Jahren",
      minimumEducation: "Mindestabschluss",
      salary: "Gehalt",
      tags: "Schlagwörter",
      questions: "Bewerbungsfragen",
      workArrangements: {
        on_site: "Vor Ort",
        hybrid: "Hybrid",
        remote: "Remote",
      },
      employmentTypes: {
        full_time: "Vollzeit",
        part_time: "Teilzeit",
        contract: "Vertrag",
        internship: "Praktikum",
      },
      worldwide: "Weltweit",
      education: {
        secondary: "Sekundarabschluss",
        bachelor: "Bachelor",
        master: "Master",
        doctorate: "Promotion",
      },
      salaryPeriods: {
        hour: "pro Stunde",
        day: "pro Tag",
        month: "pro Monat",
        year: "pro Jahr",
      },
      experienceRange: "{{min}}–{{max}} Jahre",
      experienceMin: "Ab {{min}} Jahren",
      experienceMax: "Bis {{max}} Jahre",
      questionSummary_one: "{{count}} Frage, {{required}} erforderlich",
      questionSummary_other: "{{count}} Fragen, {{required}} erforderlich",
      questionTypes: {
        short_text: "Kurzer Text",
        long_text: "Langer Text",
        number: "Ganze Zahl",
        yes_no: "Ja oder Nein",
        single_choice: "Eine Auswahl",
        multiple_choice: "Mehrfachauswahl",
      },
      required: "Erforderlich",
      optional: "Optional",
      range: "{{min}} bis {{max}}",
      atLeast: "Mindestens {{min}}",
      atMost: "Höchstens {{max}}",
      choices: "Optionen: {{options}}",
    },
  },
  shell: {
    documentTitle: "Vetchium-Administration",
    brand: "Vetchium",
    monogram: "V",
    homeLabel: "Startseite der Vetchium-Administration",
    portal: "Administration",
    footer: "Administration der Vetchium-Instanz",
    logout: "Abmelden",
    operationInProgress:
      "Schließen Sie den laufenden Vorgang ab, bevor Sie diese Seite verlassen.",
  },
  navigation: {
    menu: "Navigation",
    openMenu: "Navigation öffnen",
    overview: "Übersicht",
    users: "Administratoren",
    hubSignupDomains: "Hub-Anmeldedomänen",
    aiUsage: "KI-Nutzung von Orgs",
    moderation: "Moderation",
    profile: "Mein Profil",
    security: "Sicherheit",
  },
  theme: {
    dark: "Dunkel",
    light: "Hell",
    toggleLabel: "Zwischen hellem und dunklem Modus wechseln",
  },
  language: {
    changeError:
      "Die Sprache konnte nicht geändert werden. Bitte erneut versuchen.",
    selectorLabel: "Sprache auswählen",
  },
  common: {
    all: "Alle",
    backToLogin: "Zurück zur Anmeldung",
    cancel: "Abbrechen",
    close: "Schließen",
    confirm: "Bestätigen",
    disabled: "Deaktiviert",
    enabled: "Aktiviert",
    idempotencyConflict:
      "Diese Aktion wurde bereits mit anderen Angaben gesendet. Laden Sie die Seite neu und versuchen Sie es erneut.",
    loadError: "Diese Informationen konnten nicht geladen werden.",
    next: "Weiter",
    never: "Nie",
    notApplicable: "Nicht zutreffend",
    notEnabled: "Nicht eingerichtet",
    previous: "Zurück",
    remove: "Entfernen",
    requestError:
      "Die Anfrage konnte nicht abgeschlossen werden. Bitte erneut versuchen.",
    retry: "Erneut versuchen",
    search: "Suchen",
    save: "Änderungen speichern",
  },
  fields: {
    administrator: "Administrator",
    access: "Zugriff",
    accountType: "Kontotyp",
    actions: "Aktionen",
    confirmPassword: "Passwort bestätigen",
    email: "E-Mail-Adresse",
    domain: "Domäne",
    language: "Sprache",
    lastLogin: "Letzte Anmeldung",
    name: "Name",
    newPassword: "Neues Passwort",
    password: "Passwort",
    granted: "Erteilt",
    permission: "Berechtigung",
    recoveryCode: "Wiederherstellungscode",
    recoveryCodes: "Verbleibende Wiederherstellungscodes",
    sessionExpires: "Sitzung läuft ab",
    state: "Status",
    tenant: "Instanz",
    totpCode: "Sechsstelliger Code",
    twoFactor: "Zwei-Faktor-Authentifizierung",
    updated: "Aktualisiert",
  },
  validation: {
    displayName: "Verwenden Sie einen Namen mit 1 bis 200 Zeichen.",
    email: "Geben Sie eine gültige E-Mail-Adresse ein.",
    domain:
      "Geben Sie eine genaue Domäne wie example.com ein, ohne E-Mail-Adresse, Platzhalter oder URL.",
    disableComment: "Geben Sie einen Kommentar mit 1 bis 500 Zeichen ein.",
    newPassword:
      "Verwenden Sie 15 bis 128 Zeichen und vermeiden Sie häufig verwendete Passwortphrasen.",
    passwordMatch: "Die Passwörter stimmen nicht überein.",
    recoveryCode: "Geben Sie einen gültigen Wiederherstellungscode ein.",
    required: "Dieses Feld ist erforderlich.",
    totpCode: "Geben Sie den sechsstelligen Code ein.",
  },
  states: { active: "Aktiv", disabled: "Deaktiviert" },
  permissions: {
    "admin:view_audit_logs": {
      name: "AUDITPROTOKOLL_BETRACHTER",
      description: "Hub- und Org-Auditereignisse dieser Instanz anzeigen.",
    },
    "admin:view_users": {
      name: "ADMINISTRATOREN_ANZEIGEN",
      description:
        "Administratorkonten, deren Zugriff und Sicherheitsstatus prüfen.",
    },
    "admin:manage_users": {
      name: "ADMINISTRATOREN_VERWALTEN",
      description:
        "Administratoren einladen, aktivieren oder deaktivieren und deren Rechte ändern.",
    },
    "admin:view_hub_signup_domains": {
      name: "HUB_ANMELDEDOMÄNEN_ANZEIGEN",
      description:
        "Unternehmensdomänen prüfen, die für neue Hub-Benutzeranmeldungen zugelassen sind.",
    },
    "admin:manage_hub_signup_domains": {
      name: "HUB_ANMELDEDOMÄNEN_VERWALTEN",
      description:
        "Unternehmensdomänen für neue Hub-Benutzeranmeldungen hinzufügen, bearbeiten, deaktivieren und reaktivieren.",
    },
    "admin:view_ai_usage": {
      name: "KI_NUTZUNG_EINSEHEN",
      description:
        "Die KI-Nutzung von Organisationen prüfen, einschließlich der für Support und Missbrauchsprüfung aufbewahrten Eingaben und Ausgaben. Jeder geöffnete Text wird im Audit-Protokoll festgehalten.",
    },
    "admin:view_moderation": {
      name: "MODERATION_EINSEHEN",
      description:
        "Moderationsfälle mit ihren Meldungen und Entscheidungen lesen, einschließlich der meldenden Person.",
    },
    "admin:moderate_content": {
      name: "INHALTE_MODERIEREN",
      description:
        "Meldungen abweisen sowie Inhalte ausblenden und wiederherstellen.",
    },
    "admin:delete_content": {
      name: "INHALTE_LÖSCHEN",
      description: "Ausgeblendete Inhalte endgültig löschen.",
    },
    "admin:suspend_accounts": {
      name: "KONTEN_SPERREN",
      description:
        "Hub-Nutzer und Organisationen sperren und wieder freigeben.",
    },
    unknown: {
      description:
        "Diese Berechtigung kam nach diesem Portal hinzu. Sie bleibt erhalten, solange Sie sie nicht abschalten.",
    },
    includedBy: "Enthalten in {{permission}}",
  },
  login: {
    documentTitle: "Anmelden | Vetchium-Administration",
    title: "Anmelden",
    description: "Verwenden Sie Ihr Administratorkonto für diese Instanz.",
    action: "Anmelden",
    error: "Die E-Mail-Adresse oder das Passwort wurde nicht akzeptiert.",
    forgotPassword: "Passwort vergessen?",
  },
  twoFactor: {
    documentTitle: "Zwei-Faktor-Prüfung | Vetchium-Administration",
    title: "Identität bestätigen",
    description:
      "Geben Sie einen Code aus Ihrer Authenticator-App oder einen Wiederherstellungscode ein.",
    authenticator: "Authenticator",
    recovery: "Wiederherstellungscode",
    action: "Bestätigen",
    error: "Der Code wurde nicht akzeptiert oder die Anmeldung ist abgelaufen.",
    restart: "Anmeldung neu starten",
  },
  forgotPassword: {
    documentTitle: "Passwort zurücksetzen | Vetchium-Administration",
    title: "Passwort vergessen?",
    description:
      "Geben Sie Ihre E-Mail-Adresse ein. Falls das Konto berechtigt ist, senden wir Anweisungen zum Zurücksetzen.",
    action: "Anweisungen senden",
    success:
      "Falls das Konto berechtigt ist, wurden Anweisungen zum Zurücksetzen gesendet.",
  },
  resetPassword: {
    documentTitle: "Neues Passwort wählen | Vetchium-Administration",
    title: "Neues Passwort wählen",
    missingToken:
      "Dieser Link zum Zurücksetzen des Passworts ist unvollständig.",
    success: "Ihr Passwort wurde geändert. Sie können sich jetzt anmelden.",
    error: "Dieser Link ist ungültig oder abgelaufen.",
    action: "Passwort ändern",
  },
  completeSetup: {
    documentTitle: "Kontoeinrichtung abschließen | Vetchium-Administration",
    title: "Kontoeinrichtung abschließen",
    description:
      "Vervollständigen Sie Ihr Profil und erstellen Sie ein sicheres Passwort.",
    missingToken: "Dieser Einladungslink ist unvollständig.",
    success: "Ihr Administratorkonto ist bereit.",
    error:
      "Diese Einladung ist ungültig, abgelaufen oder wurde bereits verwendet.",
    action: "Konto erstellen",
    signIn: "Weiter zur Anmeldung",
  },
  home: {
    title: "Willkommen, {{name}}",
    description: "Ihr Administratorkonto und die aktuelle Instanzsitzung.",
    accountCard: "Kontoübersicht",
    noPermissions: "Keine administrativen Berechtigungen",
  },
  users: {
    title: "Administratoren",
    description:
      "Verwalten Sie den administrativen Zugriff und prüfen Sie die Kontosicherheit.",
    searchPlaceholder: "Nach Name oder E-Mail-Adresse suchen",
    statusFilter: "Kontostatus",
    needsAttention: "Aufmerksamkeit erforderlich",
    clearFilters: "Filter zurücksetzen",
    actionsFor: "Aktionen für {{name}}",
    page: "Seite {{page}}",
    filters: {
      permissions: "Berechtigungen",
      activity: "Anmeldeaktivität",
    },
    quickFilters: {
      noTwoFactor: "Keine Zwei-Faktor-Authentifizierung",
      neverSignedIn: "Nie angemeldet",
      dormant: "Seit 90 Tagen inaktiv",
      noAccess: "Kein zugewiesener Zugriff",
    },
    activity: {
      never: "Nie angemeldet",
      inactive30: "Seit 30 Tagen inaktiv",
      inactive90: "Seit 90 Tagen inaktiv",
    },
    empty: {
      default: "Es wurden noch keine Administratoren hinzugefügt.",
      filtered: "Keine Administratoren entsprechen diesen Filtern.",
    },
    invite: {
      action: "Administrator einladen",
      title: "Administrator einladen",
      permissions: "Anfängliche Berechtigungen",
      permissionsHint:
        "Der eingeladene Administrator startet mit den hier erteilten Berechtigungen.",
      sent: "Einladung an {{email}} gesendet. Sie läuft am {{expiresAt}} ab.",
      errors: {
        alreadyExists:
          "Ein Administrator verwendet diese E-Mail-Adresse bereits.",
        alreadyPending:
          "Für diese E-Mail-Adresse ist bereits eine Einladung offen.",
      },
    },
    disable: {
      action: "Deaktivieren",
      confirm: "Diesen Administrator deaktivieren?",
      effect:
        "Die Person wird sofort abgemeldet und kann sich bis zur Aktivierung nicht erneut anmelden.",
      done: "Der Administrator ist jetzt deaktiviert.",
    },
    enable: {
      action: "Aktivieren",
      confirm: "Diesen Administrator aktivieren?",
      effect:
        "Die Person kann sich mit ihrem vorhandenen Zugriff wieder anmelden.",
      done: "Der Administrator ist jetzt aktiv.",
    },
    access: {
      action: "Zugriff verwalten",
      title: "Zugriff verwalten",
      none: "Kein zugewiesener Zugriff",
      choosePermissions: "Berechtigungen auswählen",
      choosePermissionsHint:
        "Änderungen gelten ab der nächsten Anfrage des Administrators. Eine Berechtigung, die eine andere bereits enthält, kann nicht einzeln abgeschaltet werden.",
      saved: "Administratorzugriff aktualisiert.",
      selfWarning: "Sie ändern Ihren eigenen Zugriff",
      selfWarningDetail:
        "Wenn Sie sich selbst eine Berechtigung entziehen, gilt das sofort und ein anderer Administrator muss sie wieder erteilen.",
    },
    errors: {
      notFound: "Dieser Administrator existiert nicht mehr.",
      cannotDisableSelf: "Sie können Ihr eigenes Konto nicht deaktivieren.",
      lastManager:
        "Mindestens ein aktiver Administrator muss die Berechtigung zum Verwalten von Administratoren behalten.",
    },
  },
  hubSignupDomains: {
    title: "Hub-Anmeldedomänen",
    description:
      "Legen Sie fest, welche genauen Unternehmensdomänen dieser Mandant bei aktivierter Hub-Anmeldung akzeptiert.",
    searchPlaceholder: "Domänen suchen",
    stateFilter: "Domänenstatus",
    page: "Seite {{page}}",
    scope: {
      title: "Dies steuert nur zukünftige Anmeldungen",
      description:
        "Änderungen an dieser Liste deaktivieren keine bestehenden Hub-Benutzer. Postfachprüfung und Hub-Anmeldung werden separat umgesetzt.",
    },
    empty: {
      default: "Es wurden noch keine Hub-Anmeldedomänen hinzugefügt.",
      filtered: "Keine Hub-Anmeldedomänen entsprechen diesen Filtern.",
    },
    form: {
      domainHint:
        "Verwenden Sie eine genaue Unternehmensdomäne. Platzhalter, URLs, E-Mail-Adressen, IP-Adressen und Unicode-Eingaben werden nicht akzeptiert. Verwenden Sie Punycode für internationalisierte Domänen.",
      domainPlaceholder: "example.com",
      disabledCommentLabel: "Deaktivierungskommentar",
      disabledCommentHint:
        "Begründen Sie die Deaktivierung dieser Domäne. Der Kommentar ist erforderlich und für Domänenadministratoren sichtbar.",
    },
    create: {
      action: "Domäne hinzufügen",
      title: "Hub-Anmeldedomäne hinzufügen",
      done: "Hub-Anmeldedomäne hinzugefügt.",
    },
    edit: {
      title: "Hub-Anmeldedomäne bearbeiten",
      for: "{{domain}} bearbeiten",
      done: "Hub-Anmeldedomäne aktualisiert.",
    },
    errors: {
      alreadyExists:
        "Diese Domäne befindet sich bereits in der Zulassungsliste dieses Mandanten.",
      notFound:
        "Dieser Domäneneintrag existiert nicht mehr. Laden Sie die Seite neu und versuchen Sie es erneut.",
    },
  },
  profile: {
    title: "Mein Profil",
    description:
      "Verwalten Sie die Anzeige Ihres Namens im Administrationsportal.",
    nameCard: "Name",
    nameHint:
      "Geben Sie den Namen ein, den Sie beruflich verwenden. Sie können jede Sprache oder Schrift verwenden.",
    saved: "Profil aktualisiert.",
    saveError:
      "Ihr Profil konnte nicht aktualisiert werden. Prüfen Sie die Werte und versuchen Sie es erneut.",
  },
  reauthentication: {
    title: "Zum Fortfahren erneut anmelden",
    description:
      "Diese Aktion erfordert eine Anmeldung aus den letzten fünf Minuten. Melden Sie sich erneut an und versuchen Sie es noch einmal.",
    action: "Erneut anmelden",
    documentTitle: "Zugriff bestätigen | Vetchium Admin",
    pageTitle: "Zugriff bestätigen",
    pageDescription:
      "Geben Sie Ihr Passwort erneut ein, um zu dieser vertraulichen Seite zu gelangen. Ihre aktuelle Sitzung bleibt aktiv, wenn Sie abbrechen.",
    account: "Angemeldet als {{email}}",
    confirm: "Zugriff bestätigen",
    cancel: "Abbrechen",
    error: "Das Passwort wurde nicht akzeptiert. Versuchen Sie es erneut.",
  },
  security: {
    title: "Sicherheit",
    description:
      "Verwalten Sie Ihr Passwort und die Zwei-Faktor-Authentifizierung für diese Instanz.",
    password: {
      card: "Passwort",
      description:
        "Beim Ändern des Passworts werden alle anderen Sitzungen dieses Kontos abgemeldet.",
      action: "Passwort ändern",
      changed: "Ihr Passwort wurde geändert.",
    },
    twoFactor: {
      card: "Zwei-Faktor-Authentifizierung",
      description:
        "Eine Authenticator-App erzeugt einen sechsstelligen Code, der bei jeder Anmeldung erforderlich ist.",
      start: "Authenticator einrichten",
      scan: "Scannen Sie diesen Code mit Ihrer Authenticator-App.",
      qrLabel: "Code zur Authenticator-Einrichtung",
      manualKey: "Schlüssel zur manuellen Eingabe",
      algorithm: "Algorithmus",
      digits: "Stellen",
      period: "Codeintervall",
      seconds: "{{seconds}} Sekunden",
      enrollmentExpires: "Einrichtung läuft ab",
      confirm: "Bestätigen und aktivieren",
      disable: "Zwei-Faktor-Authentifizierung deaktivieren",
      disableConfirm: "Zwei-Faktor-Authentifizierung deaktivieren?",
      disableWarning:
        "Ihr Konto ist dann nur durch das Passwort geschützt, und alle anderen Sitzungen werden abgemeldet.",
      enabled: "Die Zwei-Faktor-Authentifizierung ist jetzt aktiviert.",
      disabled: "Die Zwei-Faktor-Authentifizierung ist jetzt deaktiviert.",
      errors: {
        alreadyEnabled:
          "Die Zwei-Faktor-Authentifizierung ist für dieses Konto bereits aktiviert.",
        incorrectCode:
          "Dieser Code stimmte nicht. Versuchen Sie es mit dem nächsten.",
        invalidEnrollment:
          "Diese Einrichtung ist abgelaufen. Starten Sie sie erneut.",
        notEnabled:
          "Die Zwei-Faktor-Authentifizierung muss aktiviert sein, bevor Wiederherstellungscodes ausgestellt werden können.",
      },
    },
    recoveryCodes: {
      title: "Wiederherstellungscodes",
      warning: "Speichern Sie diese Codes jetzt.",
      description:
        "Jeder Code meldet Sie einmal an, falls Sie Ihren Authenticator verlieren. Sie werden nur dieses eine Mal angezeigt, und frühere Codes gelten nicht mehr.",
      copyAll: "Alle Codes kopieren",
      saved: "Ich habe diese Codes gespeichert",
      regenerate: "Wiederherstellungscodes neu erzeugen",
      regenerateConfirm:
        "Wiederherstellungscodes ersetzen? Die aktuellen Codes gelten dann nicht mehr.",
      regenerated: "Neue Wiederherstellungscodes wurden ausgestellt.",
    },
  },
  notFound: {
    title: "404",
    description: "Die angeforderte Seite ist nicht verfügbar.",
    action: "Zur Startseite",
  },
} as const satisfies LocaleResource;
