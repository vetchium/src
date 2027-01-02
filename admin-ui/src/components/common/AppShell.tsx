import { useMutation, useQueryClient } from "@tanstack/react-query";
import { NavigationLabel } from "@vetchium/portal-ui/inbox";
import { PortalShell } from "@vetchium/portal-ui/shell";
import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import {
  ViewAIUsage,
  ViewAuditLogs,
  ViewHubSignupDomains,
  ViewModeration,
  ViewUsers,
} from "typespec/admin/authorization/types";
import type { FrontendLocale } from "typespec/admin/types";
import { usePreferences } from "../../app/PreferencesContext";
import { localeConfiguration } from "../../app/preferences";
import { useAuth } from "../../auth/AuthContext";
import { useCaseCountsQuery } from "../../features/moderation/queries";
import { setPreferredLanguage } from "../../features/profile/api";
import {
  type MyInfoQueryData,
  myInfoQueryKey,
  useMyInfoQuery,
} from "../../features/profile/queries";

export function AppShell() {
  const { t } = useTranslation();
  const location = useLocation();
  const auth = useAuth();
  const preferences = usePreferences();
  const queryClient = useQueryClient();
  const { data: me } = useMyInfoQuery();
  const languageMutation = useMutation({ mutationFn: setPreferredLanguage });

  useEffect(() => {
    if (me !== undefined && me.preferred_language !== preferences.language) {
      preferences.setLanguage(me.preferred_language);
    }
  }, [me, preferences]);

  const selectLanguage = async (language: FrontendLocale) => {
    await languageMutation.mutateAsync({ preferred_language: language });
    queryClient.setQueryData<MyInfoQueryData>(myInfoQueryKey, (current) =>
      current === undefined
        ? current
        : { ...current, preferred_language: language },
    );
  };
  const canViewUsers = me?.permissions.includes(ViewUsers) === true;
  const canViewHubSignupDomains =
    me?.permissions.includes(ViewHubSignupDomains) === true;
  const canViewModeration = me?.permissions.includes(ViewModeration) === true;
  const openCases = useCaseCountsQuery(canViewModeration).data?.total ?? 0;
  const selectedKey = location.pathname.startsWith("/moderation")
    ? "/moderation"
    : location.pathname.startsWith("/audit-logs")
      ? "/audit-logs"
      : location.pathname.startsWith("/users")
        ? "/users"
        : location.pathname.startsWith("/hub-signup-domains")
          ? "/hub-signup-domains"
          : location.pathname.startsWith("/ai-usage")
            ? "/ai-usage"
            : location.pathname.startsWith("/settings/profile")
              ? "/settings/profile"
              : location.pathname.startsWith("/settings/security")
                ? "/settings/security"
                : "/";
  const navigationItems = [
    { key: "/", label: t("navigation.overview") },
    ...(canViewModeration
      ? [
          {
            key: "/moderation",
            label: (
              <NavigationLabel
                counts={[
                  {
                    kind: "action",
                    count: openCases,
                    label: t("moderation.openCount", { count: openCases }),
                  },
                ]}
              >
                {t("navigation.moderation")}
              </NavigationLabel>
            ),
          },
        ]
      : []),
    ...(me?.permissions.includes(ViewAuditLogs)
      ? [{ key: "/audit-logs", label: t("auditLogs.title") }]
      : []),
    ...(canViewUsers ? [{ key: "/users", label: t("navigation.users") }] : []),
    ...(canViewHubSignupDomains
      ? [
          {
            key: "/hub-signup-domains",
            label: t("navigation.hubSignupDomains"),
          },
        ]
      : []),
    ...(me?.permissions.includes(ViewAIUsage)
      ? [{ key: "/ai-usage", label: t("navigation.aiUsage") }]
      : []),
    { key: "/settings/profile", label: t("navigation.profile") },
    { key: "/settings/security", label: t("navigation.security") },
  ];
  return (
    <PortalShell
      localization={localeConfiguration}
      navigationItems={navigationItems}
      selectedKey={selectedKey}
      onSignOut={auth.signOut}
      portalTag
      onSelectLanguage={selectLanguage}
      languagePending={languageMutation.isPending}
    />
  );
}
