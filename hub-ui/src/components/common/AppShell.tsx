import {
  CreditCardOutlined,
  HomeOutlined,
  IdcardOutlined,
  MailOutlined,
  MessageOutlined,
  ProfileOutlined,
  ReadOutlined,
  SafetyOutlined,
  SearchOutlined,
  SettingOutlined,
  StopOutlined,
  TeamOutlined,
  UserOutlined,
} from "@ant-design/icons";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useDocumentTitlePrefix } from "@vetchium/portal-ui/document-title";
import { NavigationLabel } from "@vetchium/portal-ui/inbox";
import { PortalShell } from "@vetchium/portal-ui/shell";
import type { ItemType } from "antd/es/menu/interface.js";
import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import type { FrontendLocale } from "typespec/hub/types";
import { hubAPI } from "../../api/hub";
import { usePreferences } from "../../app/PreferencesContext";
import { localeConfiguration } from "../../app/preferences";
import { useAuth } from "../../auth/AuthContext";
import { useMyApplicationCountsQuery } from "../../features/applications/queries";
import { useAwaitingConversationCountsQuery } from "../../features/messages/queries";
import {
  type MyInfoQueryData,
  myInfoQueryKey,
  useMyInfoQuery,
  usePublicProfileQuery,
} from "../../features/profile/queries";
import { SubscriptionEndingAlert } from "../../features/subscriptions/SubscriptionEndingAlert";
import { ProfileAvatar } from "./ProfileAvatar";

const navigationPaths = [
  "/timeline",
  "/articles",
  "/following",
  "/openings",
  "/applications",
  "/messages",
  "/settings/profile",
  "/settings/security",
  "/settings/preferences",
  "/settings/blocks",
  "/settings/work-emails",
  "/plan",
  "/",
] as const;

export function AppShell() {
  const { t } = useTranslation();
  const location = useLocation();
  const auth = useAuth();
  const preferences = usePreferences();
  const queryClient = useQueryClient();
  const { data: me } = useMyInfoQuery();
  // The picture is signed media read with the own profile; until it arrives,
  // or when there is none, the avatar shows the display name's initial.
  const ownProfile = usePublicProfileQuery(me?.handle ?? "", me !== undefined);
  const applicationCounts = useMyApplicationCountsQuery();
  const awaitingConversations = useAwaitingConversationCountsQuery(
    auth.authenticated,
  );
  const answerNeeded = applicationCounts.data?.awaiting_answer ?? 0;
  const requestsToAnswer = awaitingConversations.data?.requests_received ?? 0;
  const unreadConversations = awaitingConversations.data?.unread ?? 0;
  const waiting = answerNeeded + requestsToAnswer + unreadConversations;
  useDocumentTitlePrefix(
    waiting > 0 ? t("navigation.titleCount", { count: waiting }) : undefined,
  );
  const languageMutation = useMutation({
    mutationFn: (preferred_language: FrontendLocale) =>
      hubAPI.setPreferredLanguage({ preferred_language }),
  });

  useEffect(() => {
    if (me !== undefined && me.preferred_language !== preferences.language) {
      preferences.setLanguage(me.preferred_language);
    }
  }, [me, preferences]);

  const selectLanguage = async (language: FrontendLocale) => {
    await languageMutation.mutateAsync(language);
    auth.updateSession({ preferred_language: language });
    queryClient.setQueryData<MyInfoQueryData>(myInfoQueryKey, (current) =>
      current === undefined
        ? current
        : { ...current, preferred_language: language },
    );
  };
  // The own profile, with its tabs, and its posts belong to Timeline, and an
  // own Article to Articles. Another user's profile or an Org page matches no
  // entry, so nothing is selected (PST-UI-008).
  const ownProfilePath = me === undefined ? undefined : `/u/${me.handle}`;
  const selectedKey =
    location.pathname === "/"
      ? "/"
      : ownProfilePath !== undefined &&
          location.pathname.startsWith(`${ownProfilePath}/articles/`)
        ? "/articles"
        : ownProfilePath !== undefined &&
            (location.pathname === ownProfilePath ||
              location.pathname.startsWith(`${ownProfilePath}/`))
          ? "/timeline"
          : (navigationPaths.find(
              (path) => path !== "/" && location.pathname.startsWith(path),
            ) ?? "");
  const navigationItems: ItemType[] = [
    { key: "/", icon: <HomeOutlined />, label: t("navigation.home") },
    {
      key: "/messages",
      icon: <MessageOutlined />,
      label: (
        <NavigationLabel
          counts={[
            {
              kind: "action",
              count: requestsToAnswer,
              label: t("navigation.requestsToAnswer", {
                count: requestsToAnswer,
              }),
            },
            {
              kind: "unread",
              count: unreadConversations,
              label: t("navigation.unreadConversations", {
                count: unreadConversations,
              }),
            },
          ]}
        >
          {t("navigation.messages")}
        </NavigationLabel>
      ),
    },
    {
      key: "posts",
      type: "group",
      label: t("navigation.posts"),
      children: [
        {
          key: "/timeline",
          icon: <ReadOutlined />,
          label: t("navigation.timeline"),
        },
        {
          key: "/articles",
          icon: <ProfileOutlined />,
          label: t("navigation.articles"),
        },
        {
          key: "/following",
          icon: <TeamOutlined />,
          label: t("navigation.following"),
        },
        {
          key: "/settings/blocks",
          icon: <StopOutlined />,
          label: t("navigation.blocks"),
        },
      ],
    },
    {
      key: "jobs",
      type: "group",
      label: t("navigation.jobs"),
      children: [
        {
          key: "/openings",
          icon: <SearchOutlined />,
          label: t("openingSearch.navigation"),
        },
        {
          key: "/applications",
          icon: <IdcardOutlined />,
          label: (
            <NavigationLabel
              counts={[
                {
                  kind: "action",
                  count: answerNeeded,
                  label: t("navigation.applicationsNeedAnswer", {
                    count: answerNeeded,
                  }),
                },
              ]}
            >
              {t("navigation.applications")}
            </NavigationLabel>
          ),
        },
      ],
    },
    {
      key: "settings",
      type: "group",
      label: t("navigation.settings"),
      children: [
        {
          key: "/settings/profile",
          icon: <UserOutlined />,
          label: t("navigation.profile"),
        },
        {
          key: "/plan",
          icon: <CreditCardOutlined />,
          label: t("navigation.plan"),
        },
        {
          key: "/settings/security",
          icon: <SafetyOutlined />,
          label: t("navigation.security"),
        },
        {
          key: "/settings/preferences",
          icon: <SettingOutlined />,
          label: t("navigation.preferences"),
        },
        {
          key: "/settings/work-emails",
          icon: <MailOutlined />,
          label: t("navigation.workEmails"),
        },
      ],
    },
  ];
  return (
    <PortalShell
      localization={localeConfiguration}
      navigationItems={navigationItems}
      selectedKey={selectedKey}
      onSignOut={auth.signOut}
      onSelectLanguage={selectLanguage}
      languagePending={languageMutation.isPending}
      banner={<SubscriptionEndingAlert />}
      account={
        me === undefined
          ? undefined
          : {
              label: me.display_name,
              avatar: (
                <ProfileAvatar
                  size={24}
                  displayName={me.display_name}
                  src={ownProfile.data?.profile_picture_url}
                  alt=""
                />
              ),
              items: [],
            }
      }
    />
  );
}
