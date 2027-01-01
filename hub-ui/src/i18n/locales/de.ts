import type { LocaleResource } from "./en";

export const de = {
  shell: {
    documentTitle: "Vetchium",
    brand: "Vetchium",
    monogram: "V",
    homeLabel: "Vetchium-Startseite",
    footer: "Vetchium",
    accountMenu: "Kontomenü für {{account}}",
    logout: "Abmelden",
    operationInProgress:
      "Schließen Sie den laufenden Vorgang ab, bevor Sie diese Seite verlassen.",
  },
  navigation: {
    applications: "Bewerbungen",
    applicationsNeedAnswer_one: "{{count}} Bewerbung braucht Ihre Antwort",
    applicationsNeedAnswer_other: "{{count}} Bewerbungen brauchen Ihre Antwort",
    messages: "Nachrichten",
    requestsToAnswer_one: "{{count}} Anfrage zu beantworten",
    requestsToAnswer_other: "{{count}} Anfragen zu beantworten",
    unreadConversations_one: "{{count}} ungelesen",
    unreadConversations_other: "{{count}} ungelesen",
    titleCount: "({{count}}) ",
    menu: "Navigation",
    openMenu: "Navigation öffnen",
    timeline: "Timeline",
    following: "Gefolgt",
    posts: "Beiträge",
    jobs: "Stellen",
    home: "Startseite",
    profile: "Mein Profil",
    plan: "Tarif",
    settings: "Einstellungen",
    security: "Konto & Sicherheit",
    preferences: "Präferenzen",
    blocks: "Blockiert und stumm",
    workEmails: "Berufliche E-Mails",
  },
  theme: {
    toggleLabel: "Zwischen hellem und dunklem Modus wechseln",
    primaryColorLabel: "Akzentfarbe",
    primaryColorPresetsLabel: "Vorgeschlagene Farben",
    primaryColorTooLight:
      "Zu hell für weißen Text auf Schaltflächen. Wählen Sie eine dunklere Farbe.",
  },
  language: {
    selectorLabel: "Sprache auswählen",
    changeError:
      "Die Sprache konnte nicht geändert werden. Versuchen Sie es erneut.",
  },
  fields: {
    email: "E-Mail-Adresse",
    password: "Passwort",
    displayName: "Anzeigename",
    language: "Sprache",
    residentCountry: "Wohnsitzland",
    newPassword: "Neues Passwort",
    confirmPassword: "Passwort bestätigen",
    currentPassword: "Aktuelles Passwort",
    totpCode: "Authenticator-Code",
    recoveryCode: "Wiederherstellungscode",
    twoFactor: "Zwei-Faktor-Authentifizierung",
    recoveryCodes: "Verbleibende Wiederherstellungscodes",
  },
  location: {
    germany: "Deutschland",
    india: "Indien",
    singapore: "Singapur",
    "us-east": "USA Ost",
  },
  homeCountry: {
    notice:
      "Wir können Ihr Konto gerade nicht automatisch finden. Wählen Sie das Land, das Sie bei der Registrierung ausgewählt haben, und senden Sie erneut.",
    country: "Bei der Registrierung ausgewähltes Land",
    countryPlaceholder: "Land auswählen",
    countryRequired:
      "Wählen Sie das Land, das Sie bei der Registrierung ausgewählt haben.",
    location: "Standort Ihrer Daten",
    locationPlaceholder: "Standort auswählen",
    locationRequired: "Wählen Sie den Standort Ihrer Daten.",
  },
  region: {
    option: "{{country}}",
    sharedOption: "{{country}} ({{tenantId}})",
  },
  login: {
    documentTitle: "Anmelden | Vetchium",
    title: "Anmelden",
    description: "Verwenden Sie Ihr Vetchium-Konto.",
    action: "Anmelden",
    rememberMe: "Auf diesem Gerät angemeldet bleiben",
    tfaDescription: "Geben Sie den Code aus Ihrer Authenticator-App ein.",
    verify: "Prüfen und anmelden",
    useRecoveryCode: "Stattdessen Wiederherstellungscode verwenden",
    useAuthenticator: "Stattdessen Authenticator-Code verwenden",
    forgotPassword: "Passwort vergessen?",
    noAccount: "Neu bei Vetchium?",
    signup: "Konto erstellen",
  },
  twoFactor: {
    documentTitle: "Zwei-Faktor-Prüfung | Vetchium",
    title: "Identität bestätigen",
    description:
      "Geben Sie einen Authenticator-Code oder einen Wiederherstellungscode ein.",
    authenticator: "Authenticator",
    recovery: "Wiederherstellungscode",
    action: "Prüfen und anmelden",
    restart: "Anmeldung neu starten",
  },
  signup: {
    documentTitle: "Konto erstellen | Vetchium",
    title: "Konto erstellen",
    description:
      "Kostenlos. Danach senden wir Ihnen einen Link, um Ihr Passwort festzulegen.",
    name: "Ihr Name",
    nameHelp:
      "In Ihrem Profil sichtbar. Ihr dauerhafter Link beginnt mit den ersten 8 Buchstaben (A–Z) oder Ziffern daraus.",
    email: "E-Mail",
    emailHelp:
      "Für Anmeldung und Benachrichtigungen. Nie in Ihrem Profil sichtbar.",
    country: "Wohnsitzland",
    countryHelp:
      "In Ihrem Profil sichtbar. Sie können sich trotzdem weltweit bewerben.",
    countryStorage:
      "Das Land, in dem Sie wohnen, bestimmt, wo wir Ihr Konto und Ihr Profil speichern.",
    countryPlaceholder: "Land auswählen",
    location: "Standort Ihrer Daten",
    stored: "Ihre Daten werden hier gespeichert: {{location}}.",
    noRegions: "In diesem Land ist noch keine Registrierung möglich.",
    action: "Link per E-Mail senden",
    sentTitle: "E-Mails prüfen",
    sentBody:
      "Wir senden einen Link an <strong>{{email}}</strong>. Öffnen Sie ihn, um fortzufahren.",
    sentHelp:
      "Die E-Mail kann einige Minuten brauchen. Wenn sie nicht ankommt, sehen Sie im Spam-Ordner nach.",
    haveAccount: "Sie haben bereits ein Konto?",
    signin: "Anmelden",
    terms: "Allgemeine Geschäftsbedingungen",
  },
  completeSignup: {
    documentTitle: "Registrierung abschließen | Vetchium",
    title: "Passwort festlegen",
    deadLinkTitle: "Dieser Link funktioniert nicht",
    missingToken: "Dieser Registrierungslink ist unvollständig.",
    creatingFor: "Konto wird erstellt für <strong>{{email}}</strong>",
    loading: "Registrierungslink wird geladen",
    passwordRule:
      "Mindestens 15 Zeichen. Ein paar zufällige Wörter eignen sich gut.",
    action: "Konto erstellen",
    pending:
      "Ihr Konto wird fertiggestellt. Diese Seite prüft den Fortschritt weiter.",
    created: "Ihr Konto ist bereit.",
    passwordChanged:
      "Die Kontoerstellung wurde bereits mit einem anderen Passwort begonnen. Geben Sie dieses Passwort ein, um fortzufahren.",
    startAgain: "Registrierung neu beginnen",
    homedElsewhere: {
      title:
        "Sie haben bereits ein Vetchium-Konto für {{country}}, gespeichert am Standort {{location}}",
      description:
        "Diese E-Mail-Adresse gehört bereits zu diesem Konto. Melden Sie sich stattdessen damit an.",
      action: "Zur Anmeldung",
    },
  },
  forgotPassword: {
    documentTitle: "Passwort vergessen | Vetchium",
    title: "Passwort zurücksetzen",
    description: "Geben Sie die E-Mail-Adresse Ihres Kontos ein.",
    action: "Link zum Zurücksetzen senden",
    checkEmail:
      "Wenn für diese Adresse ein Konto besteht, wird ein Link zum Zurücksetzen gesendet.",
  },
  resetPassword: {
    documentTitle: "Neues Passwort wählen | Vetchium",
    missingToken:
      "Dieser Link zum Zurücksetzen des Passworts ist unvollständig.",
    title: "Neues Passwort wählen",
    action: "Passwort zurücksetzen",
    success:
      "Ihr Passwort wurde zurückgesetzt. Alle bisherigen Sitzungen wurden abgemeldet.",
  },
  common: {
    back: "Zurück",
    backToSignin: "Zurück zur Anmeldung",
    continueToSignin: "Weiter zur Anmeldung",
    cancel: "Abbrechen",
    confirm: "Bestätigen",
    disabled: "Deaktiviert",
    enabled: "Aktiviert",
    loadError: "Diese Informationen konnten nicht geladen werden.",
    retry: "Erneut versuchen",
    save: "Speichern",
    about: "Info zu {{field}}",
    optional: "(optional)",
    monthAndYear: "Monat und Jahr",
    unsavedTitle: "Ohne Speichern verlassen?",
    unsavedContent: "Ihre Eingaben gehen verloren.",
    unsavedLeave: "Verlassen",
    unsavedStay: "Weiter bearbeiten",
  },
  validation: {
    required: "Dieses Feld ist erforderlich.",
    email: "Geben Sie eine gültige E-Mail-Adresse ein.",
    displayName: "Geben Sie Ihren Namen mit höchstens 200 Zeichen ein.",
    country: "Wählen Sie Ihr Wohnsitzland.",
    newPassword:
      "Verwenden Sie 15 bis 128 Zeichen und vermeiden Sie häufige Passwörter.",
    passwordMatch: "Die Passwörter stimmen nicht überein.",
    totp: "Geben Sie den sechsstelligen Authenticator-Code ein.",
    recoveryCode: "Geben Sie einen gültigen Wiederherstellungscode ein.",
  },
  errors: {
    applicationExists:
      "Sie haben sich auf diese Stelle bereits beworben. Pro Stelle ist nur eine Bewerbung möglich, auch nach einem Rückzug.",
    openingNotAccepting: "Diese Stelle nimmt keine Bewerbungen an.",
    applicationNotFound:
      "Diese Bewerbung wurde nicht gefunden. Sie wurde möglicherweise entfernt.",
    applicationStateConflict:
      "Diese Bewerbung hat sich inzwischen geändert. Laden Sie sie neu und versuchen Sie es erneut.",
    orgUnavailable:
      "Diese Organisation ist vorübergehend nicht erreichbar. Bitte versuchen Sie es erneut.",
    conversationNotFound: "Diese Konversation existiert nicht mehr.",
    conversationPartyDeleted:
      "Diese Konversation kann nicht fortgesetzt werden: Diese Agentur existiert nicht mehr auf Vetchium.",
    chatRequestLimitReached:
      "Sie haben heute die höchstmögliche Zahl an Chat-Anfragen gesendet. Versuchen Sie es morgen erneut.",
    chatRequestExists:
      "Eine Chat-Anfrage zwischen Ihnen und dieser Agentur wartet bereits auf eine Antwort.",
    chatRequestBlocked:
      "Diese Agentur hat Ihre Chat-Anfragen vorerst oder zu dieser Stelle abgelehnt.",
    chatRequestNotFound:
      "Diese Chat-Anfrage wartet nicht mehr auf eine Antwort.",
    conversationOpen:
      "Sie können dieser Agentur bereits in Ihrer Konversation schreiben.",
    conversationClosed:
      "Sie können in dieser Konversation gerade nicht schreiben. Sie öffnet sich wieder, wenn die Agentur schreibt oder eine neue Chat-Anfrage angenommen wird.",
    agencyNotAssigned: "Diese Agentur vermittelt nicht mehr für diese Stelle.",
    orgNotFound: "Diese Organisation gibt es auf Vetchium nicht mehr.",
    openingNotFound:
      "Diese Stelle wurde nicht gefunden. Sie wurde möglicherweise geschlossen oder entfernt.",
    signupCountryNotAvailable:
      "Dieser Standort nimmt für dieses Land keine Registrierungen an. Versuchen Sie es später erneut.",
    signupUnavailable:
      "Dieser Standort nimmt derzeit keine Registrierungen aus Ihrem Land an. Versuchen Sie es später erneut.",
    generic: "Ein Fehler ist aufgetreten. Versuchen Sie es erneut.",
    invalidCredentials: "Die E-Mail-Adresse oder das Passwort ist falsch.",
    userDisabled:
      "Dieses Konto wurde deaktiviert. Wenden Sie sich an Ihre Vetchium-Administration.",
    signupDomainNotAllowed:
      "Mit dieser E-Mail-Domain ist keine Registrierung möglich. Versuchen Sie eine andere Adresse.",
    invalidSignupToken:
      "Dieser Link ist abgelaufen oder wurde bereits verwendet.",
    invalidResetToken:
      "Dieser Link zum Zurücksetzen ist ungültig oder abgelaufen.",
    incorrectPassword: "Das aktuelle Passwort ist falsch.",
    incorrectTOTP: "Dieser Authenticator-Code ist falsch.",
    incorrectRecoveryCode:
      "Dieser Wiederherstellungscode ist falsch oder wurde bereits verwendet.",
    expiredLoginChallenge:
      "Der Anmeldeversuch ist abgelaufen. Beginnen Sie erneut.",
    recentAuthenticationRequired: "Geben Sie Ihr Passwort erneut ein.",
    rateLimited: "Zu viele Versuche. Warten Sie und versuchen Sie es erneut.",
    idempotencyConflict:
      "Diese Aktion wurde bereits mit anderen Angaben gesendet. Laden Sie die Seite neu und versuchen Sie es erneut.",
    totpAlreadyEnabled:
      "Die Zwei-Faktor-Authentifizierung ist bereits aktiviert.",
    totpNotEnabled: "Die Zwei-Faktor-Authentifizierung ist nicht aktiviert.",
    invalidEnrollment: "Diese Einrichtung ist abgelaufen. Beginnen Sie erneut.",
    planNotOffered: "Dieser Tarif ist für Ihr Konto nicht verfügbar.",
    profileNotFound: "Dieses Profil wurde nicht gefunden.",
    profileUnavailable:
      "Dieses Profil ist vorübergehend nicht verfügbar. Versuchen Sie es erneut.",
    profileConflict:
      "Dieses Profil wurde anderswo geändert. Laden Sie es neu und versuchen Sie es erneut.",
    professionalEmailCodeRejected:
      "Dieser Code wurde nicht akzeptiert. Prüfen Sie ihn oder fordern Sie einen neuen an.",
    profilePictureTooLarge: "Dieses Bild ist größer als 8 MB.",
    profilePictureInvalid:
      "Dieses Bild konnte nicht angenommen werden. Verwenden Sie ein JPEG oder PNG mit mindestens 400 Pixeln je Seite.",
    emailChangeCodeRejected:
      "Dieser Code wurde nicht akzeptiert. Prüfen Sie ihn oder senden Sie einen neuen Code.",
    emailAddressUnavailable:
      "Ein anderes Vetchium-Konto verwendet diese Adresse bereits.",
    emailChangeInProgress:
      "Es läuft bereits eine andere Änderung der E-Mail-Adresse.",
    emailChangeUnavailable:
      "Die Änderung der E-Mail-Adresse konnte nicht abgeschlossen werden. Bitte versuchen Sie es erneut.",
    planRequired:
      "Für diese Funktion ist ein kostenpflichtiger Tarif erforderlich.",
    postNotFound: "Dieser Beitrag wurde nicht gefunden.",
    postUnavailable:
      "Dieser Beitrag ist vorübergehend nicht verfügbar. Versuchen Sie es erneut.",
    articleNotFound: "Dieser Artikel wurde nicht gefunden.",
    articleConflict:
      "Dieser Artikel wurde in einem anderen Tab oder auf einem anderen Gerät geändert.",
    articleSlugTaken:
      "Ein anderer Ihrer Artikel hat diese Adresse. Ändern Sie sie.",
    articleLimitReached:
      "Sie haben 200 Artikel, mehr geht nicht. Löschen Sie einen, um einen neuen zu schreiben.",
    articleImageInvalid:
      "Verwenden Sie ein JPEG oder ein PNG ohne Animation mit 16 bis 7.680 Pixeln je Seite.",
    articleImageTooLarge: "Das Bild ist größer als 8 MiB.",
    articleImageLimitReached:
      "Zu viele hochgeladene Bilder sind in keinem Artikel. Versuchen Sie es später erneut.",
    articleIncomplete:
      "Ergänzen Sie das, bevor Leser den Artikel sehen: {{fields}}.",
    postLimitReached:
      "Sie haben Ihr Limit an Beiträgen für heute erreicht. Versuchen Sie es morgen erneut.",
    postEditClosed: "Sie können einen Beitrag nur 30 Minuten lang bearbeiten.",
    postConflict:
      "Dieser Beitrag wurde anderswo geändert. Laden Sie neu und versuchen Sie es erneut.",
    postRepliesClosed:
      "Der Autor hat Antworten auf diesen Beitrag geschlossen.",
    postReplyRefused: "Sie können hier nicht antworten.",
    postQuoteRefused: "Sie können diesen Beitrag nicht zitieren.",
    postRepeatRefused: "Sie können diesen Beitrag nicht wiederholen.",
    replyNotFound: "Diese Antwort wurde nicht gefunden.",
    followRefused:
      "Sie können diesem Nutzer nicht folgen, ihm nicht antworten und ihn nicht zitieren.",
    followBlockedByYou:
      "Sie haben diesen Nutzer blockiert. Heben Sie die Blockierung auf, um ihm zu folgen.",
    followConflict:
      "Ihr Folgen hat sich während dieser Anfrage geändert. Versuchen Sie es erneut.",
    followLimitFollowing:
      "Sie folgen 5.000 Nutzern, dem Maximum. Beenden Sie ein Folgen, um einem neuen Nutzer zu folgen.",
    followLimitDaily:
      "Sie sind in den letzten 24 Stunden 200 Nutzern gefolgt, dem Maximum. Versuchen Sie es später erneut.",
    followUnavailable:
      "Die Region dieses Nutzers hat nicht geantwortet. Versuchen Sie es später erneut.",
    userSearchUnavailable:
      "Diese Region hat nicht geantwortet. Versuchen Sie es später erneut.",
  },
  profile: {
    documentTitle: "Mein Profil | Vetchium",
    title: "Mein Profil",
    description:
      "So sehen andere Hub-Nutzer und Personalverantwortliche Ihr Profil.",
    locationTitle: "Wohnort",
    residentCountryHelp:
      "Wird in Ihrem Profil angezeigt. Eine Änderung verschiebt weder Ihr Konto noch Ihre bevorzugten Arbeitsländer.",
    residentCountrySaved: "Ihr Wohnsitzland wurde gespeichert.",
    sectionIdentity: "Über Sie",
    sectionBackground: "Werdegang",
    viewPublicProfile: "Mein Profil ansehen",
    shareQr: "Über QR-Code teilen",
    shareQrAlt: "QR-Code für Ihren dauerhaften Profillink",
    loadingPublicFields: "Öffentliche Vorstellung wird geladen",
    biography: "Biografie",
    displayNameInvalid:
      "Geben Sie einen Anzeigenamen mit höchstens 200 Zeichen ein.",
    biographyTooLong: "Die Biografie darf höchstens 2.000 Zeichen enthalten.",
    savePublicFields: "Vorstellung speichern",
    discardChanges: "Änderungen verwerfen",
    publicFieldsSaved: "Ihre öffentliche Vorstellung wurde gespeichert.",
  },
  profileEmails: {
    title: "Ihre Adressen",
    privacyNote:
      "Andere Hub-Nutzer sehen weder diese Adressen noch deren Domains. Arbeitgeber und Personalvermittlungen, die nach Kandidaten suchen, sehen möglicherweise die Domains Ihrer bestätigten Adressen, aber nie die Adressen selbst.",
    whatAgenciesSeeTitle: "Was Agenturen sehen",
    whatAgenciesSeeBody:
      "Agenturen, die Ihr Profil ansehen, sehen jede verifizierte Domain mit dem Monat und Jahr der ersten und letzten Verifizierung – zum Beispiel grab.com, Mär 2023 – Okt 2026. Sie sehen die Adressen niemals.",
    addButton: "E-Mail hinzufügen",
    addTitle: "Berufliche E-Mail hinzufügen",
    addressLabel: "Berufliche E-Mail-Adresse",
    addressInvalid:
      "Geben Sie eine berufliche E-Mail-Adresse mit gültiger Domain ein.",
    add: "Hinzufügen und Code senden",
    added: "Adresse hinzugefügt und ein Bestätigungscode wurde gesendet.",
    loading: "Berufliche Adressen werden geladen",
    empty: "Noch keine beruflichen Adressen hinzugefügt.",
    notVerifiedYet: "Noch nicht bestätigt",
    verifiedDates: "Erstmals bestätigt {{first}} · Zuletzt bestätigt {{last}}",
    annualReminder:
      "Die letzte Bestätigung ist ein Jahr her. Sie können einen neuen Code anfordern, wenn Sie die Adresse noch verwenden.",
    requestCode: "Bestätigungscode senden",
    codeSent: "Ein Bestätigungscode wurde an diese Adresse gesendet.",
    codeExpires: "Code läuft {{date}} ab",
    codeLabel: "Sechsstelliger Bestätigungscode",
    verify: "Adresse bestätigen",
    verified: "Adresse bestätigt.",
    remove: "Adresse entfernen",
    confirmRemove: "Diese berufliche Adresse entfernen?",
    cancel: "Abbrechen",
    removed: "Adresse entfernt.",
  },
  profileWork: {
    title: "Berufserfahrung",
    add: "Berufserfahrung hinzufügen",
    addTitle: "Berufserfahrung hinzufügen",
    editTitle: "Berufserfahrung bearbeiten",
    editEntry: "{{title}} bearbeiten",
    deleteEntry: "{{title}} löschen",
    cancel: "Abbrechen",
    delete: "Löschen",
    confirmDelete: "Diese Berufserfahrung löschen?",
    empty: "Noch keine Berufserfahrung hinzugefügt.",
    loading: "Berufserfahrung wird geladen",
    added: "Berufserfahrung hinzugefügt.",
    updated: "Berufserfahrung aktualisiert.",
    removed: "Berufserfahrung entfernt.",
    limitReached: "Sie haben das Limit von 50 Berufserfahrungen erreicht.",
    present: "Heute",
    dateRange: "{{start}} – {{end}}",
    more: "Ort und Beschreibung",
    endPlaceholder: "Ich arbeite noch dort",
    employerDomainHelp:
      "Nur die Domain, etwa acme.com. Sie identifiziert das Unternehmen.",
    employerDomainPlaceholder: "acme.com",
    fields: {
      employerDomain: "Website des Arbeitgebers",
      jobTitle: "Berufsbezeichnung",
      startMonth: "Beginn",
      endMonth: "Ende",
      location: "Ort",
      description: "Beschreibung",
    },
    validation: {
      employer_domain: "Geben Sie nur die Domain ein, etwa acme.com.",
      job_title: "Geben Sie eine Berufsbezeichnung mit bis zu 200 Zeichen ein.",
      start_month: "Wählen Sie, wann Sie begonnen haben.",
      end_month: "Wählen Sie einen Monat ab dem Beginn.",
      location: "Beschränken Sie den Ort auf 200 Zeichen.",
      description: "Beschränken Sie die Beschreibung auf 2.000 Zeichen.",
    },
  },
  profileCertifications: {
    title: "Zertifikate",
    disclaimer:
      "Dies sind von Ihnen angegebene Links. Vetchium überprüft ihre Echtheit nicht.",
    add: "Zertifikat hinzufügen",
    addTitle: "Zertifikat hinzufügen",
    editTitle: "Zertifikat bearbeiten",
    editEntry: "{{title}} bearbeiten",
    deleteEntry: "{{title}} löschen",
    cancel: "Abbrechen",
    delete: "Löschen",
    confirmDelete: "Dieses Zertifikat löschen?",
    empty: "Noch keine Zertifikate hinzugefügt.",
    loading: "Zertifikate werden geladen",
    added: "Zertifikat hinzugefügt.",
    updated: "Zertifikat aktualisiert.",
    removed: "Zertifikat entfernt.",
    limitReached: "Sie haben das Limit von 50 Zertifikaten erreicht.",
    fields: {
      title: "Titel des Zertifikats",
      credentialUrl: "Nachweis-URL",
    },
    validation: {
      title: "Geben Sie einen Zertifikatstitel mit bis zu 200 Zeichen ein.",
      credential_url:
        "Geben Sie eine gültige HTTPS-URL ohne Benutzername, Passwort oder Fragment ein.",
    },
  },
  profileWebsites: {
    title: "Websites",
    description:
      "Links zu Ihrem Code, Ihren Texten oder beruflichen Profilen, etwa GitHub, LinkedIn, X oder Ihrer eigenen Website. Sie erscheinen unter Ihrer Biografie.",
    disclaimer:
      "Dies sind von Ihnen angegebene Links. Vetchium prüft nicht, ob sie Ihnen gehören.",
    add: "Website hinzufügen",
    addTitle: "Website hinzufügen",
    editTitle: "Website bearbeiten",
    editEntry: "{{url}} bearbeiten",
    deleteEntry: "{{url}} löschen",
    cancel: "Abbrechen",
    delete: "Löschen",
    confirmDelete: "Diese Website löschen?",
    empty: "Noch keine Websites hinzugefügt.",
    loading: "Websites werden geladen",
    added: "Website hinzugefügt.",
    updated: "Website aktualisiert.",
    removed: "Website entfernt.",
    limitReached: "Sie haben das Limit von {{limit}} Websites erreicht.",
    fields: {
      url: "Website-URL",
    },
    placeholder: "https://github.com/your-name",
    help: "Verwenden Sie die vollständige Adresse, die mit https:// beginnt.",
    validation: {
      url: "Geben Sie eine gültige HTTPS-Adresse wie https://example.com ohne Benutzername, Passwort oder Fragment ein.",
      duplicate: "Sie haben diese Website bereits hinzugefügt.",
    },
    kinds: {
      github: "GitHub",
      gitlab: "GitLab",
      linkedin: "LinkedIn",
      x: "X",
    },
  },
  profileEducation: {
    title: "Ausbildung",
    add: "Qualifikation hinzufügen",
    addTitle: "Qualifikation hinzufügen",
    editTitle: "Qualifikation bearbeiten",
    editEntry: "{{title}} bearbeiten",
    deleteEntry: "{{title}} löschen",
    cancel: "Abbrechen",
    delete: "Löschen",
    confirmDelete: "Diese Qualifikation löschen?",
    empty: "Noch keine Qualifikationen hinzugefügt.",
    loading: "Qualifikationen werden geladen",
    added: "Qualifikation hinzugefügt.",
    updated: "Qualifikation aktualisiert.",
    removed: "Qualifikation entfernt.",
    limitReached: "Sie haben das Limit von 30 Qualifikationen erreicht.",
    present: "Heute",
    unknown: "Unbekannt",
    dateRange: "{{start}} – {{end}}",
    more: "Weitere Angaben",
    endPlaceholder: "Läuft noch",
    institutionDomainHelp:
      "Nur die Domain, etwa example.edu. Sie identifiziert die Einrichtung.",
    institutionDomainPlaceholder: "example.edu",
    fields: {
      institutionDomain: "Website der Einrichtung",
      degree: "Abschluss",
      title: "Titel",
      supportingText: "Zusätzliche Angaben",
      startMonth: "Beginn",
      endMonth: "Ende",
    },
    validation: {
      institution_domain: "Geben Sie nur die Domain ein, etwa example.edu.",
      degree: "Geben Sie einen Abschluss mit bis zu 200 Zeichen ein.",
      title: "Beschränken Sie den Titel auf 200 Zeichen.",
      supporting_text:
        "Beschränken Sie die zusätzlichen Angaben auf 249 Zeichen.",
      start_month:
        "Wählen Sie einen Startmonat zwischen Januar 1900 und diesem Monat.",
      end_month: "Wählen Sie einen Monat ab dem Beginn.",
    },
  },
  profileLanguages: {
    title: "Sprachen",
    abilities: {
      speaking: "Sprechen",
      reading: "Lesen",
      writing: "Schreiben",
    },
    selectPlaceholder: "Sprachen suchen",
    count: "{{count}}/{{limit}}",
    loading: "Sprachen werden geladen",
    added: "Sprache hinzugefügt.",
    removed: "Sprache entfernt.",
  },
  profileAlias: {
    title: "Profil-Alias",
    canonicalNote:
      "Ihr dauerhafter Profillink lautet {{url}}. Ein Alias ist eine bequeme Alternative, die jederzeit freigegeben werden kann.",
    label: "Profil-Alias",
    rules:
      "3 bis 30 Kleinbuchstaben, Ziffern und einzelne Bindestriche, beginnend mit einem Buchstaben.",
    invalid:
      "Geben Sie 3 bis 30 Kleinbuchstaben ein, beginnend mit einem Buchstaben.",
    save: "Alias speichern",
    remove: "Alias entfernen",
    claiming: "Ihr Alias wird beansprucht.",
    removing: "Ihr Alias wird entfernt.",
    failed:
      "Die Alias-Änderung wurde nicht abgeschlossen. Versuchen Sie es erneut.",
    cooldown: "Sie können Ihren Alias nach {{date}} erneut ändern.",
    loading: "Alias wird geladen",
    upgradeRequired:
      "Für einen Profil-Alias ist ein kostenpflichtiger Tarif erforderlich.",
    viewPlans: "Tarife ansehen",
  },
  profilePicture: {
    title: "Profilbild",
    currentAlt: "Ihr aktuelles Profilbild",
    upload: "Bild hochladen",
    replace: "Bild ersetzen",
    remove: "Bild entfernen",
    confirmRemove: "Ihr Profilbild entfernen?",
    uploaded: "Ihr Profilbild wurde aktualisiert.",
    removed: "Ihr Profilbild wurde entfernt.",
    unsupportedType: "Wählen Sie ein JPEG- oder PNG-Bild.",
    tooLarge: "Wählen Sie ein Bild mit höchstens 8 MB.",
    requirements:
      "JPEG oder PNG, mindestens 400 Pixel je Seite und höchstens 8 MB. Metadaten werden beim Speichern entfernt.",
    loading: "Profilbild wird geladen",
    upgradeRequired:
      "Für ein Profilbild ist ein kostenpflichtiger Tarif erforderlich.",
    viewPlans: "Tarife ansehen",
  },
  blocks: {
    documentTitle: "Blockierte und stummgeschaltete Nutzer | Vetchium",
    title: "Blockierte und stummgeschaltete Nutzer",
    description:
      "Verwalten Sie Nutzer, die Sie blockiert oder stummgeschaltet haben. Ein blockierter Nutzer erfährt es; über eine Stummschaltung wird niemand informiert.",
    blockedTitle: "Blockierte Nutzer",
    blockedHelp:
      "Blockierte Nutzer können Ihnen nicht folgen, weder auf Ihre Beiträge antworten noch unter Ihren Antworten antworten oder Ihre Beiträge zitieren. Eine Blockierung beendet das Folgen in beide Richtungen. Sie können Ihre Beiträge weiterhin lesen.",
    blockedEmpty: "Sie haben niemanden blockiert.",
    blockedUndoLabel: "Blockierung aufheben",
    blockedUndo: "Blockierung von @{{handle}} aufheben",
    blockedUndoDone: "Sie haben die Blockierung von @{{handle}} aufgehoben.",
    mutedTitle: "Stummgeschaltete Nutzer",
    mutedHelp:
      "Antworten und Zitate stummgeschalteter Nutzer sehen Sie nicht in Diskussionen und Zitatlisten. Eine Stummschaltung beendet auch Ihr Folgen.",
    mutedEmpty: "Sie haben niemanden stummgeschaltet.",
    mutedUndoLabel: "Stummschaltung aufheben",
    mutedUndo: "Stummschaltung von @{{handle}} aufheben",
    mutedUndoDone: "Sie haben die Stummschaltung von @{{handle}} aufgehoben.",
    more: "Mehr laden",
    menu: {
      label: "Nutzeraktionen",
      block: "Blockieren",
      unblock: "Blockierung aufheben",
      mute: "Stummschalten",
      unmute: "Stummschaltung aufheben",
      confirmTitle: "@{{handle}} blockieren?",
      confirmContent:
        "Dieser Nutzer kann Ihnen nicht folgen, weder auf Ihre Beiträge antworten noch sie zitieren. Die Blockierung beendet das Folgen in beide Richtungen. Der Nutzer sieht, dass Sie ihn blockiert haben.",
      blocked: "Sie haben @{{handle}} blockiert.",
      unblocked: "Sie haben die Blockierung von @{{handle}} aufgehoben.",
      muteConfirmTitle: "@{{handle}} stummschalten?",
      muteConfirmContent:
        "Die Stummschaltung beendet Ihr Folgen oder Ihre offene Folgeanfrage und blendet seine Antworten und Zitate aus.",
      muted: "Sie haben @{{handle}} stummgeschaltet.",
      unmuted: "Sie haben die Stummschaltung von @{{handle}} aufgehoben.",
    },
  },
  follows: {
    follow: "Folgen",
    unfollow: "Nicht mehr folgen",
    pending: "Folgen ausstehend",
    pendingHelp:
      "Ihr Folgen wird abgeschlossen, sobald die Region von @{{handle}} antwortet.",
    muted: "Stummgeschaltet",
    followDone: "Sie folgen @{{handle}}.",
    followPendingDone:
      "Folgen ausstehend. Die Region von @{{handle}} hat noch nicht geantwortet.",
    unfollowDone: "Sie folgen @{{handle}} nicht mehr.",
    followingCount_one: "{{count}} gefolgt",
    followingCount_other: "{{count}} gefolgt",
    blockedByThem:
      "Sie können diesem Nutzer nicht folgen, ihm nicht antworten und ihn nicht zitieren.",
    blockedByYou:
      "Sie haben diesen Nutzer blockiert. Heben Sie die Blockierung auf, um ihm zu folgen.",
    unmuteDialog: {
      title: "@{{handle}} folgen und Stummschaltung aufheben?",
      content:
        "Sie haben diesen Nutzer stummgeschaltet. Wenn Sie ihm folgen, wird die Stummschaltung aufgehoben.",
      confirm: "Folgen und Stummschaltung aufheben",
    },
    range: {
      none: "Keine Follower",
      from1: "1–9 Follower",
      from10: "10–99 Follower",
      from100: "100–999 Follower",
      from1000: "1.000–9.999 Follower",
      from10000: "10.000–99.999 Follower",
      from100000: "100.000+ Follower",
    },
    page: {
      title: "Gefolgt",
      description:
        "Die Personen, deren Beiträge Sie in Ihrer Timeline sehen. Nur Sie sehen diese Liste.",
      empty:
        "Sie folgen noch niemandem. Öffnen Sie ein Profil über einen Beitrag oder eine Antwort und wählen Sie Folgen.",
      unfollowLabel: "@{{handle}} nicht mehr folgen",
    },
  },
  followingPage: {
    documentTitle: "Gefolgt | Vetchium",
    title: "Gefolgt",
    description:
      "Finden Sie Personen zum Folgen und verwalten Sie die Personen, deren Beiträge Sie in Ihrer Timeline sehen.",
    listTitle: "Personen, denen Sie folgen",
    search: {
      title: "Personen finden",
      region: "Region",
      label: "Name oder Adresse",
      placeholder: "Nach Name oder Adresse suchen",
      hint: "Geben Sie mindestens 2 Zeichen ein",
      empty: "Keine passenden Nutzer",
    },
  },
  timeline: {
    documentTitle: "Timeline | Vetchium",
    loading: "Ihre Timeline wird geladen",
    empty: {
      title: "Folgen Sie Personen, um ihre Beiträge hier zu sehen",
      composer: "Schreiben Sie oben Ihren ersten Beitrag.",
    },
  },
  posts: {
    title: "Beitrag",
    documentTitle: "Beitrag von {{name}} | Vetchium",
    pictureAlt: "Profilbild von {{name}}",
    edited: "bearbeitet",
    openInNewTab: "Beitrag in einem neuen Tab öffnen",
    replyCount_one: "{{count, number(notation: compact)}} Antwort",
    replyCount_other: "{{count, number(notation: compact)}} Antworten",
    reshareCount_one:
      "{{count, number(notation: compact)}} Wiederholung oder Zitat",
    reshareCount_other:
      "{{count, number(notation: compact)}} Wiederholungen und Zitate",
    repeatedBy: "Von {{name}} wiederholt",
    repeatedByYou: "Sie haben wiederholt",
    repliesTab: "Antworten ({{count, number(notation: compact)}})",
    quotesTab: "Zitate ({{count, number(notation: compact)}})",
    repeat: {
      menu: "Wiederholen oder zitieren",
      menuRepeated: "Wiederholen oder zitieren (bereits wiederholt)",
      button: "Wiederholen",
      undo: "Wiederholung rückgängig machen",
      done: "Wiederholt",
      undone: "Wiederholung rückgängig gemacht",
    },
    tags: {
      label: "Schlagwörter",
      optional: "Optional. Bis zu {{max}} Schlagwörter.",
      placeholder: "Schlagwörter hinzufügen",
      unavailable: "Die Schlagwörter konnten nicht geladen werden",
      aria: "Schlagwörter dieses Beitrags",
    },
    menu: {
      label: "Beitragsaktionen",
    },
    allowReplies: {
      turnOn: "Antworten einschalten",
      turnOff: "Antworten ausschalten",
      label: "Antworten erlauben",
      on: "Antworten sind eingeschaltet",
      off: "Antworten sind ausgeschaltet",
    },
    repliesClosed: "Der Autor hat Antworten ausgeschaltet",
    repliesOff: "Sie haben Antworten ausgeschaltet. Nur Sie können antworten.",
    loading: "Beiträge werden geladen",
    empty: "Noch keine Beiträge.",
    more: "Mehr laden",
    muted: "Sie haben diesen Nutzer stummgeschaltet",
    composer: {
      label: "Beitrag schreiben",
      placeholder: "Sag etwas Nützliches",
      open: "Neuer Beitrag",
      counter: "{{count}} von {{max}} Zeichen",
      submit: "Veröffentlichen",
    },
    upgrade: {
      title: "Beiträge erfordern den Silver-Tarif",
      description: "Wechseln Sie zu Silver, um Beiträge zu schreiben.",
      link: "Tarife ansehen",
    },
    edit: {
      button: "Bearbeiten",
      label: "Beitrag bearbeiten",
      save: "Änderungen speichern",
    },
    remove: {
      button: "Entfernen",
      title: "Diesen Beitrag entfernen?",
      content:
        "Der Text wird gelöscht. Das lässt sich nicht rückgängig machen.",
      done: "Ihr Beitrag wurde entfernt.",
    },
    notFound: {
      title: "Beitrag nicht gefunden",
      description:
        "Der Autor hat diesen Beitrag entfernt, oder er existiert nicht.",
    },
    reply: {
      button: "Auf diesen Beitrag antworten",
      boxReply: "Antwort an {{name}}",
      boxOwn: "Zu Ihrem Beitrag ergänzen",
    },
    quote: {
      own: "Du kannst deinen eigenen Beitrag nicht zitieren",
      button: "Zitieren",
      title: "Diesen Beitrag zitieren",
      openingTitle: "Diese Stelle zitieren",
      label: "Ihre Worte",
      submit: "Zitat veröffentlichen",
      done: "Ihr Zitat wurde veröffentlicht.",
    },
    embed: {
      label: "Zitiertes Element",
      unavailable: "Dieser Beitrag ist nicht verfügbar",
      nested: "Zitiert einen Beitrag von {{name}}",
      nestedOpening: "Zitiert eine Stelle",
      openIt: "Öffnen",
      unavailableHelp:
        "Er wurde entfernt, oder seine Region hat nicht geantwortet. Versuchen Sie es später erneut.",
    },
    quotes: {
      title: "Zitate",
      empty: "Noch keine Zitate.",
      partial:
        "Einige Elemente sind jetzt nicht verfügbar. Versuchen Sie es später erneut.",
    },
    thread: {
      loading: "Antworten werden geladen",
      loadingTab: "Antworten werden geladen",
      empty: "Noch keine Antworten.",
      tabEmpty: "Noch keine Antworten.",
      submit: "Antworten",
      menu: "Antwortaktionen",
      reply: "Antworten",
      editLabel: "Antwort bearbeiten",
      removeTitle: "Diese Antwort entfernen?",
      removeContent:
        "Der Text wird gelöscht. Das kann nicht rückgängig gemacht werden.",
      removed: "Ihre Antwort wurde entfernt.",
      hide: "Ausblenden",
      unhide: "Einblenden",
      hidden: "Vom Autor des Beitrags ausgeblendet",
      hiddenLabel: "Ausgeblendet",
      unavailable: "Diese Antwort ist nicht verfügbar",
      loadMoreReplies: "Weitere Antworten laden",
      loadMoreRepliesLabel:
        "Weitere Antworten laden (öffnet in einem neuen Tab)",
      posted: "Antwort gesendet",
      viewIt: "Ansehen",
      showMore_one:
        "{{count, number(notation: compact)}} weitere Antwort anzeigen",
      showMore_other:
        "{{count, number(notation: compact)}} weitere Antworten anzeigen",
      hideReplies: "Antworten ausblenden",
      replyTo: "{{name}} antworten",
      replyingTo: "Antwort an {{name}}",
      replyingToYou: "Antwort an Sie",
      addingToYours: "Zu Ihrer Antwort ergänzen",
      author: "Autor",
      postRemoved: "Der Beitrag wurde entfernt",
      replyGone: "Diese Antwort ist nicht verfügbar.",
      stillPending:
        "Die Region der Person, die den Beitrag schrieb, hat noch nicht geantwortet. Wählen Sie in einer Minute erneut „Antworten“, um das Ergebnis zu sehen.",
      fromReply: "Sie sehen die Antworten ab der verlinkten Antwort.",
      showAll: "Alle Antworten anzeigen",
      tabContext: "Antwort auf einen Beitrag von @{{handle}}",
    },
  },
  profileView: {
    tabs: {
      profile: "Profil",
      posts: "Beiträge",
      replies: "Antworten",
      articles: "Artikel",
    },
    edit: "Mein Profil bearbeiten",
    documentTitle: "{{name}} | Vetchium",
    pictureAlt: "Profilbild von {{name}}",
    workTitle: "Berufserfahrung",
    educationTitle: "Ausbildung",
    certificationsTitle: "Zertifikate",
    languagesTitle: "Sprachen",
    websitesLabel: "Websites",
    empty: "Noch keine Angaben geteilt.",
    present: "Heute",
    unknown: "Unbekannt",
    dateRange: "{{start}} – {{end}}",
    share: "Profil teilen",
    qrAlt: "QR-Code für den dauerhaften Profillink",
    loading: "Profil wird geladen…",
    notFound: "Diese Profiladresse ist ungültig.",
    abilities: {
      speaking: "Sprechen",
      reading: "Lesen",
      writing: "Schreiben",
    },
  },
  security: {
    documentTitle: "Konto & Sicherheit | Vetchium",
    title: "Konto & Sicherheit",
    description:
      "Verwalten Sie E-Mail-Adresse, Passwort und zweiten Faktor für die Anmeldung.",
  },
  emailChange: {
    title: "E-Mail-Adresse",
    description:
      "Mit dieser Adresse melden Sie sich an und erhalten Kontonachrichten. Sie wird nie in Ihrem Profil angezeigt.",
    current: "Aktuelle Adresse",
    start: "E-Mail-Adresse ändern",
    effects:
      "Eine Änderung meldet alle anderen Browser ab und macht zuvor gesendete Links zum Zurücksetzen des Passworts ungültig.",
    newAddress: "Neue E-Mail-Adresse",
    sameAddress: "Geben Sie eine andere als Ihre aktuelle Adresse ein.",
    sendCode: "Bestätigungscode senden",
    codeSent:
      "Falls {{address}} verwendet werden kann, ist ein sechsstelliger Code unterwegs. Er läuft um {{time}} ab.",
    noCodeHint:
      "Kein Code erhalten? Prüfen Sie die Adresse. Eine Adresse, die bereits zu einem Vetchium-Konto gehört, erhält keinen Code.",
    codeLabel: "Sechsstelliger Code",
    codeInvalid: "Geben Sie den sechsstelligen Code aus der E-Mail ein.",
    confirm: "Neue Adresse bestätigen",
    resend: "Neuen Code senden",
    cancel: "Abbrechen",
    applying: "Ihre neue E-Mail-Adresse wird übernommen …",
    changed:
      "Ihre E-Mail-Adresse wurde geändert. Andere Browser wurden abgemeldet.",
  },
  preferences: {
    documentTitle: "Präferenzen | Vetchium",
    title: "Präferenzen",
    description: "Legen Sie fest, wie Vetchium für Sie arbeitet.",
    languageTitle: "Anzeigesprache",
    languageHelp:
      "Gilt für dieses Portal und für die E-Mails, die Vetchium Ihnen sendet.",
    jobSearchTitle: "Jobsuche",
    jobCountries: "Bevorzugte Arbeitsländer",
    jobCountriesHelp:
      "Wählen Sie bis zu 10 Länder. Ohne Auswahl suchen Sie weltweit. Eine Änderung des Wohnsitzlands ändert diese Auswahl nicht.",
    saved: "Ihre Einstellung wurde gespeichert.",
    idealJob: "Mein idealer Job",
    idealJobHelp:
      "Nicht in Ihrem Profil. Wird bei Bewerbungen mit Unternehmen geteilt.",
    idealJobTooLong: "Verwenden Sie höchstens 2.000 Zeichen.",
    lookingForJob: "Ich suche gerade einen Job",
    lookingForJobHelp: "Nur Sie sehen das.",
    saveIdealJob: "Idealen Job speichern",
    discardChanges: "Änderungen verwerfen",
    unsavedChanges: "Nicht gespeicherte Änderungen",
    agencyRequestsTitle: "Chat-Anfragen von Agenturen",
    agenciesMayRequest: "Agenturen dürfen mir Chat-Anfragen senden",
    agenciesMayRequestHelp1:
      "Personalvermittlungen auf Vetchium können Sie bitten, zu einer Stellenausschreibung eine Konversation zu beginnen. Sie sehen Ihre E-Mail-Adresse niemals.",
    agenciesMayRequestHelp2:
      "Wenn Sie dies deaktivieren, erhalten Sie keine neuen Chat-Anfragen von Agenturen. Angenommene Konversationen gehen weiter, und Sie können selbst weiterhin Chat-Anfragen senden.",
    idealJobPlaceholder:
      "Zum Beispiel: Backend-Entwicklung für Zahlungen in Go, remote oder in München",
  },
  workEmails: {
    documentTitle: "Berufliche E-Mails | Vetchium",
    title: "Berufliche E-Mails",
    description:
      "Weisen Sie nach, dass Sie eine Adresse bei einem aktuellen oder früheren Arbeitgeber kontrollieren. Die Bestätigung belegt weder Ihre Berufsbezeichnung noch Ihren Beschäftigungszeitraum.",
  },
  reauthentication: {
    documentTitle: "Identität bestätigen | Vetchium",
    title: "Identität bestätigen",
    description: "Melden Sie sich vor sensiblen Änderungen erneut an.",
    action: "Erneut anmelden",
    pageTitle: "Passwort bestätigen",
    pageDescription: "Dies schützt sensible Kontoänderungen.",
    account: "Angemeldet als {{email}}",
    confirm: "Passwort bestätigen",
    error: "Das Passwort wurde nicht akzeptiert.",
  },
  passwordChange: {
    title: "Passwort ändern",
    description:
      "Durch die Passwortänderung werden alle anderen Browser abgemeldet; diese Sitzung bleibt bestehen.",
    action: "Passwort ändern",
    success:
      "Ihr Passwort wurde geändert und andere Sitzungen wurden abgemeldet.",
  },
  tfa: {
    title: "Zwei-Faktor-Authentifizierung",
    description:
      "Verwenden Sie beim Anmelden eine Authenticator-App als zusätzliche Prüfung.",
    enable: "Authenticator einrichten",
    confirm: "Authenticator bestätigen",
    disable: "Authenticator deaktivieren",
    disabled: "Die Zwei-Faktor-Authentifizierung wurde deaktiviert.",
    enabled: "Die Zwei-Faktor-Authentifizierung wurde aktiviert.",
    regenerated: "Neue Wiederherstellungscodes wurden erstellt.",
    regenerate: "Wiederherstellungscodes ersetzen",
    regenerateConfirm: "Alle vorhandenen Wiederherstellungscodes ersetzen?",
    disableConfirm: "Zwei-Faktor-Authentifizierung deaktivieren?",
    disableWarning:
      "Authenticator- und Wiederherstellungscodes werden bei der Anmeldung nicht mehr verlangt.",
    enrollmentInstructions:
      "Fügen Sie diesen Schlüssel Ihrer Authenticator-App hinzu und geben Sie danach den sechsstelligen Code ein.",
    qrLabel: "QR-Code zur Authenticator-Einrichtung",
    manualKey: "Schlüssel zur manuellen Eingabe",
    algorithm: "Algorithmus",
    digits: "Stellen",
    period: "Aktualisierungsintervall",
    seconds: "{{seconds}} Sekunden",
    expires: "Einrichtung läuft ab",
  },
  recoveryCodes: {
    title: "Wiederherstellungscodes",
    warning: "Speichern Sie diese Wiederherstellungscodes jetzt.",
    description:
      "Jeder Code funktioniert einmal. Vorhandene Codes wurden ersetzt und können nicht erneut angezeigt werden.",
    copyAll: "Alle Wiederherstellungscodes kopieren",
    saved: "Ich habe die Codes gespeichert",
  },
  orgPage: {
    tagsUnavailable: "Schlagwörter konnten nicht geladen werden",
    apply: "Bewerben",
    youApplied: "Sie haben sich auf diese Stelle beworben.",
    viewApplication: "Bewerbung ansehen",
    documentTitle: "Organisation | Vetchium",
    openingDocumentTitle: "Stelle | Vetchium",
    basedIn: "Sitz: {{country}}",
    openings: "Stellen",
    loading: "Organisation wird geladen",
    notFound: "Organisation nicht gefunden.",
    openingNotFound: "Stelle nicht gefunden.",
    unavailable:
      "Diese Organisation ist vorübergehend nicht erreichbar. Versuchen Sie es erneut.",
    empty: "Keine Stellen entsprechen diesen Filtern.",
    previous: "Zurück",
    next: "Weiter",
    titleSearch: "Titel suchen",
    search: "Suchen",
    posted: "Veröffentlicht am {{date}}",
    postedAndUpdated:
      "Veröffentlicht am {{posted}} · Aktualisiert am {{updated}}",
    applyHelp:
      "Ihr Profil wird mit Ihrer Bewerbung gesendet, dazu optional ein Anschreiben.",
    applyHelpQuestions_one:
      "Ihr Profil wird mit Ihrer Bewerbung gesendet, dazu Ihre Antwort auf {{count}} Frage.",
    applyHelpQuestions_other:
      "Ihr Profil wird mit Ihrer Bewerbung gesendet, dazu Ihre Antworten auf {{count}} Fragen.",
    questions: {
      heading: "Fragen zur Bewerbung",
      summary_one: "{{count}} Frage, {{required}} erforderlich",
      summary_other: "{{count}} Fragen, {{required}} erforderlich",
      required: "Erforderlich",
      optional: "Optional",
      range: "{{min}} bis {{max}}",
      atLeast: "Mindestens {{min}}",
      atMost: "Höchstens {{max}}",
      choices: "Optionen: {{options}}",
      types: {
        short_text: "Kurzer Text",
        long_text: "Langer Text",
        number: "Ganze Zahl",
        yes_no: "Ja oder Nein",
        single_choice: "Eine Auswahl",
        multiple_choice: "Mehrfachauswahl",
      },
    },
    notAccepting: "Diese Stelle nimmt keine Bewerbungen an.",
    agencySuggestedTitle: "{{agency}} hat Ihnen diese Stelle vorgeschlagen",
    agencySuggestedBody: "Am {{date}} in",
    yourConversation: "Ihrer Konversation",
    agencySuggestedCredit:
      "Sie können sie bei Ihrer Bewerbung anrechnen lassen.",
    agencies: {
      title: "Personalvermittlungen für diese Stelle",
      intro:
        "Diese Personalvermittlungen besetzen diese Stelle. Bitten Sie eine um ein Gespräch darüber; sie sieht Ihren Namen und Ihr Profil, sobald sie antwortet.",
      requestChat: "Chat anfragen",
      openConversation: "Konversation öffnen",
      viewConversation: "Konversation ansehen",
      pending: "Anfrage ausstehend",
      sentAt: "Gesendet am {{date}}",
      viewRequest: "Anfrage ansehen",
      accept: "Annehmen",
      accepted: "Sie können {{agency}} jetzt schreiben.",
      declinedOpening: "Für diese Stelle abgelehnt",
      declinedSender: "Abgelehnt bis {{date}}",
      dialogTitle: "Chat mit {{agency}} anfragen",
      openingLabel: "Stelle",
      noteLabel: "Notiz (optional)",
      noteHelp: "Schreiben Sie, warum Sie diese Stelle interessiert.",
      dialogHelp_one:
        "{{agency}} sieht Ihren Namen und Ihr Profil, sobald sie antwortet. Sie können {{count}} Chat-Anfrage pro Tag senden.",
      dialogHelp_other:
        "{{agency}} sieht Ihren Namen und Ihr Profil, sobald sie antwortet. Sie können bis zu {{count}} Chat-Anfragen pro Tag senden.",
      send: "Anfrage senden",
      sent: "Chat-Anfrage an {{agency}} gesendet.",
    },
    remoteWorldwide: "Weltweit",
    experienceRange: "{{min}}–{{max}} Jahre",
    experienceMin: "Ab {{min}} Jahren",
    experienceMax: "Bis {{max}} Jahre",
    fields: {
      details: "Details",
      description: "Beschreibung",
      language: "Sprache",
      country: "Land",
      workArrangement: "Arbeitsmodell",
      locationDetails: "Standortdetails",
      remoteEligibility: "Remote-Berechtigung",
      employmentType: "Beschäftigungsart",
      positions: "Stellen",
      experienceYears: "Erfahrung in Jahren",
      minimumEducation: "Mindestabschluss",
      salary: "Gehalt",
      tags: "Schlagwörter",
      tag: "Schlagwort",
    },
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
    education: {
      secondary: "Sekundarstufe",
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
  },
  openingSearch: {
    navigation: "Stellen",
    documentTitle: "Stellen | Vetchium",
    title: "Stellen",
    description:
      "Finden Sie Stellen bei Organisationen in allen Ländern, in denen Vetchium verfügbar ist.",
    keyword: "Suchbegriff",
    keywordPlaceholder: "Stellentitel oder Unternehmen",
    keywordLength: "Geben Sie 2 bis 200 Zeichen ein.",
    search: "Suchen",
    moreFilters: "Weitere Filter",
    any: "Beliebig",
    anyTime: "Beliebiger Zeitraum",
    org: "Organisation",
    orgPlaceholder: "Name oder Domain eingeben",
    orgOption: "{{name}} ({{domain}})",
    orgTypeMore: "Geben Sie mindestens zwei Zeichen ein",
    orgNoneFound: "Keine Organisationen gefunden",
    orgsUnavailable: "Organisationen konnten nicht geladen werden",
    tags: "Schlagwörter",
    tagsHelp: "Bis zu fünf. Stellen mit mehr davon stehen weiter oben.",
    countries: "Wo Sie arbeiten dürfen",
    countriesHelp:
      "Bis zu zehn. Remote-Stellen, die für eines davon oder weltweit offen sind, passen ebenfalls.",
    posted: "Veröffentlicht",
    postedWithin: {
      1: "Letzte 24 Stunden",
      7: "Letzte Woche",
      30: "Letzter Monat",
    },
    experience: "Ihre Berufserfahrung in Jahren",
    experienceHelp:
      "Stellen, deren Spanne sie einschließt, und Stellen ohne Angabe.",
    education: "Ihr höchster Abschluss",
    educationHelp:
      "Stellen, die ihn oder weniger verlangen, und Stellen ohne Angabe.",
    salary: "Nur Stellen mit Gehaltsangabe",
    loading: "Stellen werden geladen",
    empty: "Keine Stellen entsprechen dieser Suche.",
    clearFilters: "Filter zurücksetzen",
    results: "Ergebnisse",
    missingTitle: "Keine Antwort von {{locations}}",
    missingDescription:
      "Einige Stellen werden nicht angezeigt. Auch Stellen in anderen Ländern können fehlen.",
    orgsMissing:
      "Keine Antwort von {{locations}}. Einige Organisationen werden möglicherweise nicht vorgeschlagen.",
    matchShared:
      "Für die beste Übereinstimmung wird der Text Ihres idealen Jobs ohne Ihren Namen und Ihr Konto an alle Vetchium-Standorte gesendet.",
    sortBy: "Sortieren nach",
    sortNewest: "Neueste",
    sortMatch: "Beste Übereinstimmung mit meinem idealen Job",
    matchNeedsIdealJob:
      "Speichern Sie Ihren idealen Job, um nach Übereinstimmung zu sortieren.",
    addIdealJob: "Idealen Job hinzufügen",
    idealJobMissing:
      "Ihr idealer Job ist nicht gespeichert, daher können Stellen nicht nach Übereinstimmung sortiert werden.",
    previous: "Zurück",
    next: "Weiter",
  },
  applications: {
    documentTitle: "Bewerbungen | Vetchium",
    title: "Bewerbungen",
    subtitle:
      "Stellen, auf die Sie sich beworben haben, der jeweilige Stand und was Ihre Antwort braucht.",
    loading: "Bewerbungen werden geladen",
    back: "Alle Bewerbungen",
    otherRegion:
      "Dieser Link gehört zu einem anderen Konto. Melden Sie sich ab und mit der E-Mail-Adresse dieses Kontos an, um dessen Bewerbungen zu sehen.",
    stillPending:
      "Das dauert länger als üblich. Ihre Anfrage bleibt erhalten; öffnen Sie diese Seite gleich noch einmal, um das Ergebnis zu sehen.",
    tabs: {
      active: "Aktiv",
      closed: "Abgeschlossen",
      count: "{{label}} ({{count}})",
    },
    list: {
      dates: "Beworben am {{applied}} · Aktualisiert am {{updated}}",
      emptyActive:
        "Sie haben keine aktiven Bewerbungen. Öffnen Sie eine Stelle auf der Seite einer Organisation, um sich zu bewerben.",
      emptyClosed: "Noch keine abgeschlossenen Bewerbungen.",
      emptyFiltered: "Keine Bewerbungen passen zu diesen Filtern.",
      more: "Mehr anzeigen",
    },
    filters: {
      search: "Nach Organisation oder Stellentitel suchen",
      awaitingAnswer: "Braucht Ihre Antwort",
      clear: "Filter zurücksetzen",
    },
    status: {
      applied: "Beworben",
      in_review: "In Prüfung",
      interviewing: "Im Gespräch",
      offered: "Angebot erhalten",
      offer_accepted: "Angebot angenommen",
      joined: "Eingetreten",
      not_selected: "Nicht ausgewählt",
      declined: "Von Ihnen abgelehnt",
      withdrawn: "Zurückgezogen",
    },
    outcome: {
      not_selected:
        "{{org}} hat entschieden, diese Bewerbung nicht weiterzuverfolgen.",
      declined: "Sie haben diese Stelle nicht angetreten.",
      withdrawn: "Sie haben diese Bewerbung zurückgezogen.",
    },
    pending: {
      interview_response: "Auf ein Gespräch antworten",
      background_check_consent: "Auf eine Hintergrundprüfung antworten",
      offer_response: "Auf das Angebot antworten",
    },
    detail: {
      documentTitle: "Bewerbung | Vetchium",
      notFound: "Bewerbung nicht gefunden.",
      orgUnavailable:
        "Diese Organisation ist vorübergehend nicht erreichbar, daher kann der aktuelle Stand Ihrer Bewerbung nicht angezeigt werden. Bitte versuchen Sie es erneut.",
      nothingToDo: "Im Moment braucht nichts Ihre Antwort.",
      answers: {
        title: "Ihre Antworten",
        help: "Die Fragen so, wie sie bei Ihrer Bewerbung gestellt wurden.",
        notAnswered: "Nicht beantwortet",
      },
      idealJob: {
        title: "Ihr geteilter idealer Job",
        help: "So, wie er beim Bewerben gespeichert war. Spätere Änderungen wirken sich hier nicht aus.",
      },
      yourApplication: "Ihre Bewerbung",
      number: "Bewerbung",
      opening: "Stelle",
      viewOpening: "Stelle ansehen",
      orgDecides:
        "{{org}} entscheidet, wie es mit Ihrer Bewerbung weitergeht. Sie erhalten eine E-Mail, wenn etwas Ihre Antwort braucht.",
    },
    withdraw: {
      action: "Bewerbung zurückziehen",
      title: "Diese Bewerbung zurückziehen?",
      body: "{{org}} sieht, dass Sie zurückgezogen haben. Gespräche und Angebote zu dieser Bewerbung enden.",
      cannotReapply: "Sie können sich auf diese Stelle nicht erneut bewerben.",
      conflict:
        "Diese Bewerbung hat sich inzwischen geändert und kann nicht mehr zurückgezogen werden. Laden Sie sie neu, um den Stand zu sehen.",
    },
    interviews: {
      title: "Gespräche",
      number: "Gespräch {{number}}",
      cancelled: "Abgesagt",
      accepted: "Zugesagt",
      rescheduleRequested: "Anderer Termin erbeten",
      needsAnswer: "Braucht Ihre Antwort",
      when: "{{when}} · {{minutes}} Minuten",
      yourNote: "Ihre Nachricht: {{note}}",
      accept: "Zusagen",
      requestAnotherTime: "Anderen Termin erbitten",
      performedBy:
        "Dieses Vorstellungsgespräch wird von {{provider}} ({{domain}}) für {{org}} durchgeführt.",
    },
    reschedule: {
      title: "Anderen Termin erbitten",
      send: "Anfrage senden",
      note: "Nachricht an die Organisation",
      help: "Schreiben Sie, was Ihnen stattdessen passt. Bis zu 500 Zeichen.",
      invalid: "Geben Sie eine Nachricht mit 1 bis 500 Zeichen ein.",
    },
    consent: {
      title: "Einwilligung zur Hintergrundprüfung",
      body: "{{org}} bittet um Ihre Einwilligung für diese Prüfungen. Es wird nichts erfasst, bevor Sie zustimmen.",
      give: "Einwilligen",
      decline: "Ablehnen",
      declineTitle: "Einwilligung ablehnen?",
      declineBody:
        "Es wird keine Prüfung erfasst. {{org}} entscheidet, wie es weitergeht.",
      disclosureTitle: "Offenlegung von {{provider}}",
      performer: {
        org: "Durchgeführt von {{org}}.",
        provider:
          "Diese Zuverlässigkeitsüberprüfung wird von {{provider}} ({{domain}}) für {{org}} durchgeführt.",
        other: "Im Auftrag von {{org}} durchgeführt.",
      },
    },
    checkTypes: {
      identity: "Identität",
      education: "Ausbildung",
      employment: "Beschäftigung",
      criminal: "Strafregister",
      address: "Adresse",
      credit: "Bonität",
      drug: "Drogentest",
    },
    offer: {
      title: "Angebot",
      respondBy: "Antwort bis",
      joiningDate: "Vorgeschlagenes Eintrittsdatum",
      letter: "Angebotsschreiben ansehen",
      accept: "Angebot annehmen",
      decline: "Angebot ablehnen",
      acceptTitle: "Dieses Angebot annehmen?",
      acceptBody: "{{org}} erfährt, dass Sie angenommen haben.",
      declineTitle: "Dieses Angebot ablehnen?",
      declineBody:
        "{{org}} erfährt, dass Sie abgelehnt haben. Das lässt sich nicht rückgängig machen.",
      status: {
        extended: "Offen",
        accepted: "Angenommen",
        declined: "Abgelehnt",
        expired: "Abgelaufen",
      },
    },
  },
  apply: {
    loading: "Wird geladen",
    documentTitle: "Bewerben | Vetchium",
    title: "Bewerben",
    subtitle: "{{title}} · {{org}}",
    alreadyApplied: "Sie haben sich auf diese Stelle bereits beworben.",
    viewApplication: "Bewerbung ansehen",
    viewApplications: "Bewerbungen ansehen",
    willSee: "Das sieht {{org}}",
    editProfile: "Mein Profil bearbeiten",
    summary: {
      biography: "Biografie",
      included: "Enthalten",
      none: "Keine",
      work: "Berufserfahrung",
      roles_one: "{{count}} Position",
      roles_other: "{{count}} Positionen",
      education: "Ausbildung",
      entries_one: "{{count}} Eintrag",
      entries_other: "{{count}} Einträge",
      certifications: "Zertifikate",
      languages: "Sprachen",
      websites: "Websites",
      links_one: "{{count}} Link",
      links_other: "{{count}} Links",
      idealJob: "Idealer Job",
      editIdealJob: "Meinen idealen Job bearbeiten",
    },
    snapshotNote:
      "Die Organisation erhält eine Kopie Ihres Profils im heutigen Stand. Spätere Änderungen wirken sich nicht darauf aus. Ihr Foto, Ihre E-Mail-Adresse und Ihre beruflichen E-Mails werden nie weitergegeben.",
    coverNote: {
      title: "Anschreiben",
      label: "Anschreiben (optional)",
      invalid: "Das Anschreiben darf höchstens 5.000 Zeichen lang sein.",
      placeholder: "Warum diese Stelle, und was Ihr Profil nicht sagt.",
    },
    referredBy: {
      title: "Empfohlen von",
      description:
        "Wenn eine Agentur Ihnen geholfen hat, diese Stelle zu finden, wählen Sie sie aus und sie wird Ihrer Bewerbung angerechnet. Keine Agentur auszuwählen ist völlig in Ordnung.",
      noAgency: "Keine Agentur",
      suggestedOn: "hat diese Stelle am {{date}} vorgeschlagen",
      anotherAgency: "Eine andere Agentur",
      agencyDomain: "Domain der Agentur",
      notEligible:
        "{{domain}} ist keine Agentur, die an dieser Stelle arbeitet. Prüfen Sie die Domain oder wählen Sie eine andere Agentur oder keine.",
    },
    submit: "Bewerbung absenden",
    once: "Sie können sich auf jede Stelle nur einmal bewerben. Sie können später zurückziehen, sich aber nicht erneut bewerben.",
    steps: {
      title: "Ihre Bewerbung",
      profile: "Ihr Profil",
      profileHelp: "Wird im aktuellen Stand geteilt",
      questions: "Fragen",
      requiredAnswered_one:
        "{{answered}} von {{count}} Pflichtfrage beantwortet",
      requiredAnswered_other:
        "{{answered}} von {{count}} Pflichtfragen beantwortet",
      allOptional: "Alle optional",
      coverNote: "Anschreiben",
      optional: "Optional",
    },
    questions: {
      title: "Fragen von {{org}}",
      required: "Beantworten Sie diese Frage.",
      range: "Von {{min}} bis {{max}}",
      atLeast: "{{min}} oder mehr",
      atMost: "Bis zu {{max}}",
      wholeNumber: "Geben Sie eine ganze Zahl ein.",
      outOfRange: "Geben Sie eine ganze Zahl ein: {{bounds}}.",
      chooseAny: "Wählen Sie alle zutreffenden aus.",
      yes: "Ja",
      no: "Nein",
      changed: "{{org}} hat diese Frage geändert. Prüfen Sie Ihre Antwort.",
      changedTitle: "Die Fragen haben sich geändert",
      changedHelp:
        "Die Organisation hat ihre Fragen geändert, nachdem Sie diese Seite geöffnet haben. Antworten, die weiterhin passen, bleiben erhalten; prüfen Sie die markierten Fragen und bewerben Sie sich erneut.",
    },
  },
  notFound: {
    title: "Seite nicht gefunden",
    description: "Die angeforderte Seite existiert nicht.",
    action: "Zur Startseite",
  },
  setup: {
    welcome: "Willkommen, {{name}}",
    description:
      "Einmal einrichten. Passende Stellen finden und sich mit dem Profil bewerben.",
    title: "Einrichten",
    progress: "{{done}} von {{total}} erledigt",
    hide: "Einrichtung ausblenden",
    hidden:
      "Ausgeblendet. Ergänzen Sie den Rest jederzeit unter Mein Profil und Präferenzen.",
    finished: "Alles eingerichtet.",
    stepLabel: "Einrichtungsschritt",
    stepOption: "{{number}}. {{title}}",
    stepDone: "{{number}}. {{title}} (erledigt)",
    onProfile: "In Ihrem Profil",
    notOnProfile: "Nicht in Ihrem Profil",
    saveAndContinue: "Speichern und weiter",
    continue: "Weiter",
    skip: "Überspringen",
    saved: "Gespeichert.",
    unsaved: "Nicht gespeicherte Änderungen",
    editOnProfile: "In Mein Profil bearbeiten",
    onlyYou: "(nur Sie sehen das)",
    idealJobMissing: "Beschreiben Sie zuerst Ihren idealen Job.",
    biographyMissing: "Schreiben Sie zuerst eine Zeile über sich.",
    steps: {
      idealJob: {
        title: "Idealer Job",
        heading: "Was ist Ihr idealer Job?",
        intro: "Damit finden wir passende Stellen.",
      },
      work: {
        title: "Berufserfahrung",
        heading: "Wo haben Sie gearbeitet?",
        intro: "Beginnen Sie mit Ihrer aktuellen oder letzten Stelle.",
      },
      education: {
        title: "Ausbildung",
        heading: "Wo haben Sie gelernt oder studiert?",
        intro: "Beginnen Sie mit Ihrem neuesten Abschluss.",
      },
      languages: {
        title: "Sprachen",
        heading: "Welche Sprachen verwenden Sie?",
        intro: "Fügen Sie die hinzu, in denen Sie arbeiten können.",
      },
      about: {
        title: "Über Sie",
        heading: "Stellen Sie sich vor",
        intro: "Zwei oder drei Zeilen genügen.",
      },
    },
  },
  home: {
    documentTitle: "Startseite | Vetchium",
    title: "Hallo, {{name}}",
    needsYou: "Zu erledigen",
    applicationsBody_one: "{{count}} Bewerbung wartet auf Ihre Antwort",
    applicationsBody_other: "{{count}} Bewerbungen warten auf Ihre Antwort",
    applicationsAction: "Antworten",
    searchLabel: "Stellen suchen",
    justLooking: "Nur mal umsehen?",
    matchesTitle: "Passend zu Ihrem idealen Job",
    seeAll: "Alle ansehen",
    matchesLoading: "Passende Stellen werden geladen",
    matchesEmpty: "Noch keine passenden Stellen in Ihrer Region.",
    browseOpenings: "Stellen durchsuchen",
    matchesNeedIdealJob:
      "Sagen Sie, was Sie suchen, um passende Stellen zu sehen.",
    profileTitle: "Ihr Profil",
    profileReady: "Bereit für Bewerbungen",
    profileLoading: "Ihr Profil wird geladen",
    viewProfile: "So sehen es andere",
    checklist: {
      work: "Berufserfahrung hinzufügen",
      education: "Ausbildung hinzufügen",
      languages: "Sprachen hinzufügen",
      about: "Sich vorstellen",
    },
    securityTitle: "Konto schützen",
    securityAction: "2FA aktivieren",
    supportBody: "Vetchium unterstützen und Foto sowie eigenen Link erhalten.",
    supportAction: "Tarife ansehen",
  },
  plans: {
    endingSoon: "Ihr kostenpflichtiger Zugang endet am {{date}}.",
    endingSoonDetail:
      "Verlängern Sie vorher, um Ihre kostenpflichtigen Funktionen zu behalten. Wir haben auch Ihre Kontoadresse benachrichtigt.",
    endingSoonAction: "Tarife ansehen",
    documentTitle: "Tarife | Vetchium",
    title: "Tarife",
    description:
      "Wählen Sie den Tarif, der zu Ihrer Art passt, Inhalte zu teilen und Kontakte zu knüpfen. Sie können ihn jederzeit ändern.",
    descriptionPaid:
      "Danke, dass Sie die Entwicklung des Vetchium-FOSS-Projekts unterstützen.",
    loadingLabel: "Ihr Abonnement wird geladen",
    billingIntervalLabel: "Abrechnungsintervall",
    annualSaving: "1 Monat sparen",
    pricingNote:
      "Zahlungen werden derzeit simuliert, Ihnen wird also nichts berechnet.",
    recommended: "Empfohlen",
    planCardLabel: "Tarif {{plan}}",
    yourPlan: "Ihr Tarif",
    currentBadge: "Aktuell",
    freePrice: "Kostenlos",
    freePriceCaption: "für immer",
    pricePeriod: {
      month: "pro Monat",
      year: "pro Jahr",
    },
    descriptions: {
      free: "Das Wesentliche für Ihre professionelle Präsenz.",
      silver:
        "Mehr Möglichkeiten, sich auszudrücken und Ihr Profil zu personalisieren.",
    },
    featuresTitle: "Enthaltene Leistungen",
    features: {
      professionalProfile: "Professionelles Profil erstellen",
      standardPosts: "Standardbeiträge veröffentlichen",
      professionalNetwork: "Professionelles Netzwerk erweitern",
      everythingInFree: "Alles aus Kostenlos",
      longPosts: "Lange Beiträge",
      profilePictures: "Unterstützung für Profilbilder",
      profileAlias: "Ein eigener Profil-Alias",
    },
    currentTitle: "Aktueller Tarif",
    currentPlan: "Tarif",
    currentInterval: "Abrechnungsintervall",
    currentPeriod: "Aktueller Zeitraum",
    periodRange: "{{start}} – {{end}}",
    scheduledChange: "Wechselt am {{date}} zu {{plan}} ({{interval}}).",
    scheduledCancellation: "Endet am {{date}}, zum Ende des Zeitraums.",
    fossBullet:
      "Die kostenpflichtigen Tarife unterstützen die Entwicklung des Vetchium-FOSS-Projekts.",
    unknownPlanTitle: "Dieser Tarif kann hier nicht geändert werden",
    unknownPlanDescription:
      "Ihr Abonnement verwendet einen Tarif ({{plan}}), den diese Version des Portals nicht kennt. Aktualisieren Sie die App, um den Tarif zu ändern.",
    confirmTitle: "Änderung bestätigen",
    confirmDescription:
      "Dies wird am {{date}}, zum Ende des aktuellen Zeitraums, wirksam.",
    confirmDescriptionNoDate:
      "Dies wird zum Ende des aktuellen Zeitraums wirksam.",
    confirmBack: "Zurück",
    interval: {
      month: "Monatlich",
      year: "Jährlich",
    },
    names: {
      "hub-free-tier": "Kostenlos",
      "hub-silver-tier": "Silber",
    },
    actions: {
      current: "Aktueller Tarif",
      keep: "Diesen Tarif behalten",
      upgrade: "Upgrade",
      switchToAnnual: "Zu jährlich wechseln",
      switchAtPeriodEnd: "Zum Zeitraumende wechseln",
      switchToFree: "Zum kostenlosen Tarif wechseln",
    },
  },
  terms: {
    documentTitle: "Allgemeine Geschäftsbedingungen | Vetchium",
    title: "Allgemeine Geschäftsbedingungen",
    general:
      "Diese Bedingungen beschreiben, wie Vetchium seine Plattform bereitstellt. Die vollständigen rechtlichen Bedingungen werden veröffentlicht, bevor Vetchium allgemein verfügbar ist.",
    profileClaimsTitle: "Angaben im beruflichen Profil",
    profileClaimsBody:
      "Berufserfahrung, Ausbildung, Zertifikate sowie Domains von Arbeitgebern und Bildungseinrichtungen werden von Nutzern angegeben und von Vetchium nicht überprüft, sofern dies nicht ausdrücklich vermerkt ist. Vetchium kann Profileinträge oder Domains ausblenden oder entfernen, wenn sie als irreführend, rechtswidrig, missbräuchlich, unsicher oder anderweitig problematisch eingestuft werden.",
    paymentsTitle: "Zahlungen",
    paymentsBody:
      "Vetchium-Tarife werden noch nicht abgerechnet. Sobald Zahlungen aktiviert sind, werden hier Zahlungsbedingungen zu Preisen, Abrechnungszeiträumen, Erstattungen und Kündigungen veröffentlicht, bevor eine Zahlung erfolgt.",
  },
  messages: {
    viewOpening: "Stelle ansehen",
    chatRequest: "Chat-Anfrage",
    sentAt: "Gesendet am {{date}}",
    incomingTitle: "{{agency}} möchte mit Ihnen über diese Stelle chatten",
    incomingHelp:
      "Wenn Sie annehmen, können Sie und {{agency}} einander schreiben. Wenn Sie ablehnen, wählen Sie, ob die Agentur zu anderen Stellen erneut fragen darf.",
    accept: "Annehmen",
    acceptedToast: "Sie haben die Chat-Anfrage von {{agency}} angenommen.",
    declinedToast: "Chat-Anfrage abgelehnt.",
    declineOpening: "Nicht diese Stelle",
    declineOpeningConfirm:
      "Ablehnen? {{agency}} kann Sie zu dieser Stelle nicht erneut fragen.",
    declineSender_one: "Nicht für {{count}} Tag",
    declineSender_other: "Nicht für {{count}} Tage",
    declineSenderConfirm_one:
      "Ablehnen? {{agency}} kann Ihnen {{count}} Tag lang keine Chat-Anfrage senden.",
    declineSenderConfirm_other:
      "Ablehnen? {{agency}} kann Ihnen {{count}} Tage lang keine Chat-Anfrage senden.",
    sentPending:
      "Ihre Chat-Anfrage vom {{date}} wartet auf die Antwort von {{agency}}.",
    sentDeclinedOpening:
      "{{agency}} hat Chat-Anfragen zu dieser Stelle abgelehnt. Zu einer anderen Stelle können Sie noch fragen.",
    sentDeclinedSender:
      "{{agency}} hat Ihre Chat-Anfragen bis zum {{date}} abgelehnt.",
    sentExpired:
      "Ihre Chat-Anfrage vom {{date}} ist verfallen, bevor {{agency}} geantwortet hat.",
    closedTitle: "Sie können {{agency}} gerade nicht schreiben",
    closedBody:
      "Die Konversation öffnet sich wieder, wenn {{agency}} schreibt oder eine neue Chat-Anfrage angenommen wird. Öffnen Sie dazu eine von der Agentur vorgeschlagene Stelle und senden Sie dort eine Chat-Anfrage:",
    closedBodyNoOpenings:
      "Die Konversation öffnet sich wieder, wenn {{agency}} schreibt oder eine neue Chat-Anfrage angenommen wird.",
    snippetIncoming: "Möchte über eine Stelle chatten",
    snippetSent: {
      pending: "Ihre Chat-Anfrage ist offen",
      declined: "Ihre Chat-Anfrage wurde abgelehnt",
      expired: "Ihre Chat-Anfrage ist verfallen",
    },
    loadEarlier: "Ältere Nachrichten laden",
    documentTitle: "Nachrichten | Vetchium",
    title: "Nachrichten",
    agency: "Agentur",
    empty:
      "Noch keine Nachrichten. Wenn sich Personalvermittlungen bezüglich Stellenausschreibungen melden, erscheinen Ihre Konversationen hier.",
    loading: "Konversation wird geladen…",
    selectPrompt: "Wählen Sie eine Konversation zum Lesen aus.",
    unavailableTitle: "Wir konnten diese Konversation nicht laden",
    unavailableBody:
      "Die Region von {{agency}} hat nicht geantwortet. Ihre Nachrichten sind sicher; versuchen Sie es gleich noch einmal.",
    tryAgain: "Erneut versuchen",
    you: "Sie",
    openingSuggestion: "Stellenvorschlag",
    openingUnavailable: "Stellenausschreibung nicht verfügbar",
    viewAndApply: "Ansehen und bewerben",
    readOnlyTitle: "Konversation ist schreibgeschützt",
    readOnlyBody: "Diese Konversation ist schreibgeschützt.",
    replyPlaceholder: "Antwort schreiben",
    emailPrivateNotice: "Agenturen sehen Ihre E-Mail-Adresse niemals.",
    send: "Senden",
    snippetSuggestion: "Stellenvorschlag",
    snippetConversation: "Konversation mit Agentur",
    subtitle:
      "Personalvermittlungen, die Sie zu Stellen kontaktiert haben, und Ihre Chat-Anfragen an sie. Sie können Ihre eigenen Nachrichten löschen; die Vermittlung sieht dann nur, dass eine Nachricht gelöscht wurde.",
    deleteAction: "Löschen",
    deleteMessage: "Nachricht löschen",
    deleteMessageConfirm:
      "Diese Nachricht löschen? {{agency}} sieht, dass eine Nachricht gelöscht wurde, aber nicht ihren Inhalt.",
    messageDeleted: "Nachricht gelöscht",
    filterWithCount: "{{filter}} ({{count}})",
    filterAll: "Alle",
    filterRequestsReceived: "Zu beantworten",
    filterUnread: "Ungelesen",
    requestTag: "Anfrage",
    unreadCount_one: "{{count}} ungelesen",
    unreadCount_other: "{{count}} ungelesen",
    emptyRequestsReceived: "Keine Chat-Anfrage wartet auf Ihre Antwort.",
    emptyUnread: "Keine ungelesenen Nachrichten.",
    answerRequest: "Beantworten",
    openConversation: "Öffnen",
  },
  articles: {
    imageDeleted: "Bild gelöscht",
    diagram: "Diagramm",
    footnotes: "Fußnoten",
    footnoteBack: "Zurück zu Verweis {{reference}}",
    taskDone: "Erledigt",
    taskOpen: "Offen",
    tag: "Artikel",
    readMore: "Weiterlesen",
    readingTime_one: "{{count}} Min. Lesezeit",
    readingTime_other: "{{count}} Min. Lesezeit",
    updated: "Aktualisiert am {{date}}",
    documentTitle: "{{title}} | Vetchium",
    notFoundTitle: "Artikel nicht gefunden",
    notFoundDescription:
      "Diesen Artikel gibt es nicht, oder er ist nicht veröffentlicht.",
    unpublish: "Veröffentlichung aufheben",
    unpublishTitle: "Veröffentlichung dieses Artikels aufheben?",
    unpublishContent:
      "Leser sehen ihn nicht mehr. Antworten, Zitate und Wiederholungen kehren zurück, wenn Sie ihn wieder veröffentlichen.",
    unpublishDone: "Veröffentlichung aufgehoben",
    profileEmpty: "Noch keine Artikel.",
    field: {
      slug: "Adresse",
      title: "Titel",
      body: "Text",
    },
  },
} as const satisfies LocaleResource;
