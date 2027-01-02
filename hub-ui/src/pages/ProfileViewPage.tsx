import {
  BankOutlined,
  EnvironmentOutlined,
  IdcardOutlined,
  MoreOutlined,
  QrcodeOutlined,
  SafetyCertificateOutlined,
  TranslationOutlined,
} from "@ant-design/icons";
import {
  App,
  Button,
  Card,
  Dropdown,
  Flex,
  List,
  Popover,
  QRCode,
  Space,
  Tabs,
  Timeline,
  Typography,
} from "antd";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams, useSearchParams } from "react-router";
import type { RelationshipState } from "typespec/hub/blocks/blocks";
import type {
  EducationalQualification,
  LanguageAbility,
  ProfileMonth,
  PublicProfile,
  WorkExperience,
} from "typespec/hub/profile/public";
import {
  isCredentialURL,
  isProfileAddress,
  Reading,
  Speaking,
  Writing,
} from "typespec/hub/profile/public";
import { usePreferences } from "../app/PreferencesContext";
import { APIErrorAlert } from "../components/common/APIErrorAlert";
import { DotList } from "../components/common/DotList";
import { NoIndex } from "../components/common/NoIndex";
import { ProfileAvatar } from "../components/common/ProfileAvatar";
import { useBlockActionMutation } from "../features/blocks/queries";
import { FollowButton } from "../features/follows/FollowButton";
import { FollowingTab } from "../features/follows/FollowingTab";
import { followerRangeKeys } from "../features/follows/followerRange";
import {
  useFollowingCountQuery,
  useRelationshipStateQuery,
} from "../features/follows/queries";
import { ReportDialog } from "../features/moderation/ReportDialog";
import { PostsTab } from "../features/posts/PostsTab";
import { RepliesTab } from "../features/posts/RepliesTab";
import { canonicalProfileURL } from "../features/profile/canonical";
import {
  useMyInfoQuery,
  usePublicProfileQuery,
} from "../features/profile/queries";
import { WebsiteLink } from "../features/profile/WebsiteLink";
import { countryOptions } from "../i18n/countries";

const abilities: readonly LanguageAbility[] = [Speaking, Reading, Writing];

function SectionCard({
  icon,
  title,
  empty,
  children,
}: {
  icon: ReactNode;
  title: string;
  empty: boolean;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  return (
    <Card
      title={
        <Space>
          {icon}
          {title}
        </Space>
      }
    >
      {empty ? (
        <Typography.Text type="secondary">
          {t("profileView.empty")}
        </Typography.Text>
      ) : (
        children
      )}
    </Card>
  );
}

function WorkExperienceTimeline({
  entries,
  month,
}: {
  entries: WorkExperience[];
  month: (value?: ProfileMonth) => string;
}) {
  const { t } = useTranslation();
  return (
    <Timeline
      items={entries.map((work) => ({
        key: work.id,
        content: (
          <Space orientation="vertical" size="small">
            <Typography.Text strong>{work.job_title}</Typography.Text>
            <Typography.Text>{work.employer_domain}</Typography.Text>
            <Typography.Text type="secondary">
              {t("profileView.dateRange", {
                start: month(work.start_month),
                end: month(work.end_month),
              })}
            </Typography.Text>
            {work.location !== undefined ? (
              <Typography.Text>{work.location}</Typography.Text>
            ) : null}
            {work.description !== undefined ? (
              <Typography.Paragraph>{work.description}</Typography.Paragraph>
            ) : null}
          </Space>
        ),
      }))}
    />
  );
}

function EducationTimeline({
  entries,
  month,
}: {
  entries: EducationalQualification[];
  month: (value?: ProfileMonth) => string;
}) {
  const { t } = useTranslation();
  return (
    <Timeline
      items={entries.map((education) => ({
        key: education.id,
        content: (
          <Space orientation="vertical" size="small">
            <Typography.Text strong>{education.degree}</Typography.Text>
            <Typography.Text>{education.institution_domain}</Typography.Text>
            {education.title !== undefined ? (
              <Typography.Text>{education.title}</Typography.Text>
            ) : null}
            {education.start_month !== undefined ||
            education.end_month !== undefined ? (
              <Typography.Text type="secondary">
                {t("profileView.dateRange", {
                  start:
                    education.start_month === undefined
                      ? t("profileView.unknown")
                      : month(education.start_month),
                  end: month(education.end_month),
                })}
              </Typography.Text>
            ) : null}
            {education.supporting_text !== undefined ? (
              <Typography.Paragraph>
                {education.supporting_text}
              </Typography.Paragraph>
            ) : null}
          </Space>
        ),
      }))}
    />
  );
}

/** Block and mute controls for another user's profile (PST-BLK-008). */
function BlockMenu({
  profile,
  state,
}: {
  profile: PublicProfile;
  state: RelationshipState;
}) {
  const { t } = useTranslation();
  const { message, modal } = App.useApp();
  const block = useBlockActionMutation("block");
  const unblock = useBlockActionMutation("unblock");
  const mute = useBlockActionMutation("mute");
  const unmute = useBlockActionMutation("unmute");
  const mutations = [block, unblock, mute, unmute];
  const pending = mutations.some((mutation) => mutation.isPending);
  const [reporting, setReporting] = useState(false);
  const run = (
    mutation: typeof block,
    done: "blocked" | "unblocked" | "muted" | "unmuted",
  ) =>
    mutation.mutate(profile.handle, {
      onSuccess: () =>
        void message.success(
          t(`blocks.menu.${done}`, { handle: profile.handle }),
        ),
    });
  return (
    <>
      <Dropdown
        trigger={["click"]}
        // Moves focus into the menu when it opens, so Enter on the button
        // and then the arrow keys and Enter choose an item.
        autoFocus
        disabled={pending}
        menu={{
          items: [
            state.blocked
              ? {
                  key: "unblock",
                  label: t("blocks.menu.unblock"),
                  onClick: () => run(unblock, "unblocked"),
                }
              : {
                  key: "block",
                  label: t("blocks.menu.block"),
                  onClick: () =>
                    modal.confirm({
                      title: t("blocks.menu.confirmTitle", {
                        handle: profile.handle,
                      }),
                      content: t("blocks.menu.confirmContent"),
                      okText: t("blocks.menu.block"),
                      cancelText: t("common.cancel"),
                      okButtonProps: { danger: true },
                      onOk: () => run(block, "blocked"),
                    }),
                },
            state.muted
              ? {
                  key: "unmute",
                  label: t("blocks.menu.unmute"),
                  onClick: () => run(unmute, "unmuted"),
                }
              : {
                  key: "mute",
                  label: t("blocks.menu.mute"),
                  onClick: () =>
                    // A mute ends a follow, so ask before it does (PST-UI-014).
                    state.follow === "none"
                      ? run(mute, "muted")
                      : modal.confirm({
                          title: t("blocks.menu.muteConfirmTitle", {
                            handle: profile.handle,
                          }),
                          content: t("blocks.menu.muteConfirmContent"),
                          okText: t("blocks.menu.mute"),
                          cancelText: t("common.cancel"),
                          onOk: () => run(mute, "muted"),
                        }),
                },
            {
              key: "report",
              label: t("moderation.report.action"),
              onClick: () => setReporting(true),
            },
          ],
        }}
      >
        <Button
          size="small"
          icon={<MoreOutlined />}
          loading={pending}
          aria-label={t("blocks.menu.label")}
        />
      </Dropdown>
      <APIErrorAlert error={mutations.find((m) => m.error)?.error} />
      {reporting ? (
        <ReportDialog
          target={{ type: "hub_user", address: profile.handle }}
          onClose={() => setReporting(false)}
        />
      ) : null}
    </>
  );
}

/** Follow and block controls under another user's name (PST-UI-011). */
function RelationshipControls({ profile }: { profile: PublicProfile }) {
  const state = useRelationshipStateQuery(profile.handle, true);
  if (state.data === undefined) return null;
  return (
    <Flex gap="small" wrap align="start">
      <FollowButton handle={profile.handle} state={state.data} />
      <BlockMenu profile={profile} state={state.data} />
    </Flex>
  );
}

const profileTabs = [
  "profile",
  "posts",
  "articles",
  "replies",
  "following",
] as const;
type ProfileTab = (typeof profileTabs)[number];

function isProfileTab(value: string | null): value is ProfileTab {
  return profileTabs.some((tab) => tab === value);
}

function ProfileContents({ profile }: { profile: PublicProfile }) {
  const { t } = useTranslation();
  const preferences = usePreferences();
  const { data: me } = useMyInfoQuery();
  // The open tab lives in the URL so reload, back, and links keep it.
  const [search, setSearch] = useSearchParams();
  const requested = search.get("tab");
  const openTab = (key: string) =>
    setSearch(
      (current) => {
        const next = new URLSearchParams(current);
        if (key === "profile") next.delete("tab");
        else next.set("tab", key);
        return next;
      },
      { replace: true },
    );
  const country =
    countryOptions(preferences.language).find(
      (option) => option.value === profile.resident_country,
    )?.label ?? profile.resident_country;
  const month = (value?: ProfileMonth) =>
    value === undefined
      ? t("profileView.present")
      : new Intl.DateTimeFormat(preferences.language, {
          year: "numeric",
          month: "long",
          timeZone: "UTC",
        }).format(new Date(`${value}-01T00:00:00Z`));
  const canonicalURL = canonicalProfileURL(profile.handle);
  const isOwn = me?.handle === profile.handle;
  // Only the user sees who they follow (PST-FOL-012).
  const tab: ProfileTab =
    isProfileTab(requested) && (requested !== "following" || isOwn)
      ? requested
      : "profile";
  const following = useFollowingCountQuery(isOwn);
  const languageDisplay = new Intl.DisplayNames([preferences.language], {
    type: "language",
  });

  return (
    <Space orientation="vertical" size="large" className="full-width">
      <title>
        {t("profileView.documentTitle", { name: profile.display_name })}
      </title>
      <Card>
        <Flex gap="large" wrap align="start">
          <ProfileAvatar
            size={120}
            displayName={profile.display_name}
            src={profile.profile_picture_url}
            alt={t("profileView.pictureAlt", { name: profile.display_name })}
          />
          {/* The text column takes the remaining width and wraps below the
              avatar on narrow screens; minWidth lets long names wrap instead
              of stretching the card. */}
          <Flex vertical gap="small" style={{ flex: "1 1 20rem", minWidth: 0 }}>
            <div>
              <Typography.Title
                level={1}
                style={{ marginBottom: 0, overflowWrap: "anywhere" }}
              >
                {profile.display_name}
              </Typography.Title>
              <DotList>
                <Typography.Text type="secondary">
                  @{profile.handle}
                </Typography.Text>
                <Typography.Text type="secondary">
                  <EnvironmentOutlined /> {country}
                </Typography.Text>
              </DotList>
              <div>
                <DotList>
                  <Typography.Text type="secondary">
                    {t(followerRangeKeys[profile.follower_range])}
                  </Typography.Text>
                  {isOwn && following.data !== undefined ? (
                    <Link to="?tab=following">
                      {t("follows.followingCount", {
                        count: following.data,
                      })}
                    </Link>
                  ) : null}
                </DotList>
              </div>
            </div>
            <Space size="middle" wrap>
              <Popover
                trigger="click"
                content={
                  <Space orientation="vertical" align="center">
                    <QRCode
                      value={canonicalURL}
                      size={160}
                      aria-label={t("profileView.qrAlt")}
                    />
                    <Typography.Link href={canonicalURL} copyable>
                      {canonicalURL}
                    </Typography.Link>
                  </Space>
                }
              >
                <Button size="small" icon={<QrcodeOutlined />}>
                  {t("profileView.share")}
                </Button>
              </Popover>
              {me?.handle === profile.handle ? (
                <Link to="/settings/profile">{t("profileView.edit")}</Link>
              ) : me !== undefined ? (
                <RelationshipControls profile={profile} />
              ) : null}
            </Space>
            {profile.biography !== undefined ? (
              <Typography.Paragraph
                style={{ marginBottom: 0, overflowWrap: "anywhere" }}
              >
                {profile.biography}
              </Typography.Paragraph>
            ) : null}
            {/* PROF-WEB-008: contact points sit with the identity, under the
                biography. */}
            {profile.websites.length > 0 ? (
              <Flex
                component="ul"
                wrap
                gap="4px 16px"
                aria-label={t("profileView.websitesLabel")}
                style={{ listStyle: "none", margin: 0, padding: 0 }}
              >
                {profile.websites.map((website) => (
                  <li
                    key={website.id}
                    style={{ minWidth: 0, overflowWrap: "anywhere" }}
                  >
                    <WebsiteLink url={website.url} />
                  </li>
                ))}
              </Flex>
            ) : null}
          </Flex>
        </Flex>
      </Card>
      <Tabs
        activeKey={tab}
        onChange={openTab}
        items={[
          {
            key: "profile",
            label: t("profileView.tabs.profile"),
            children: (
              <Space orientation="vertical" size="large" className="full-width">
                <SectionCard
                  icon={<IdcardOutlined />}
                  title={t("profileView.workTitle")}
                  empty={profile.work_experiences.length === 0}
                >
                  <WorkExperienceTimeline
                    entries={profile.work_experiences}
                    month={month}
                  />
                </SectionCard>
                <SectionCard
                  icon={<BankOutlined />}
                  title={t("profileView.educationTitle")}
                  empty={profile.educational_qualifications.length === 0}
                >
                  <EducationTimeline
                    entries={profile.educational_qualifications}
                    month={month}
                  />
                </SectionCard>
                <SectionCard
                  icon={<SafetyCertificateOutlined />}
                  title={t("profileView.certificationsTitle")}
                  empty={profile.certifications.length === 0}
                >
                  <List
                    itemLayout="horizontal"
                    dataSource={profile.certifications}
                    renderItem={(certification) => (
                      <List.Item>
                        <List.Item.Meta
                          avatar={<SafetyCertificateOutlined />}
                          title={
                            isCredentialURL(certification.credential_url) ? (
                              <a
                                href={certification.credential_url}
                                target="_blank"
                                rel="noopener noreferrer"
                              >
                                {certification.title}
                              </a>
                            ) : (
                              certification.title
                            )
                          }
                        />
                      </List.Item>
                    )}
                  />
                </SectionCard>
                <SectionCard
                  icon={<TranslationOutlined />}
                  title={t("profileView.languagesTitle")}
                  empty={profile.language_abilities.length === 0}
                >
                  <Space
                    orientation="vertical"
                    size="middle"
                    className="full-width"
                  >
                    {abilities
                      .filter((ability) =>
                        profile.language_abilities.some(
                          (entry) => entry.ability === ability,
                        ),
                      )
                      .map((ability) => (
                        <div key={ability}>
                          <Typography.Title level={5}>
                            {t(`profileView.abilities.${ability}`)}
                          </Typography.Title>
                          <Space wrap>
                            {profile.language_abilities
                              .filter((entry) => entry.ability === ability)
                              .map((entry) => (
                                <Typography.Text key={entry.language_tag}>
                                  {languageDisplay.of(entry.language_tag) ??
                                    entry.language_tag}
                                </Typography.Text>
                              ))}
                          </Space>
                        </div>
                      ))}
                  </Space>
                </SectionCard>
              </Space>
            ),
          },
          {
            key: "posts",
            label: t("profileView.tabs.posts"),
            children: (
              <PostsTab
                handle={profile.handle}
                isOwner={me?.handle === profile.handle}
              />
            ),
          },
          {
            key: "articles",
            label: t("profileView.tabs.articles"),
            children: (
              <PostsTab
                handle={profile.handle}
                isOwner={isOwn}
                kind="article"
              />
            ),
          },
          {
            key: "replies",
            label: t("profileView.tabs.replies"),
            children: (
              <RepliesTab
                handle={profile.handle}
                isOwner={me?.handle === profile.handle}
              />
            ),
          },
          ...(isOwn
            ? [
                {
                  key: "following",
                  label: t("follows.page.title"),
                  children: <FollowingTab />,
                },
              ]
            : []),
        ]}
      />
    </Space>
  );
}

export function ProfileViewPage() {
  return (
    <>
      <NoIndex />
      <ProfileView />
    </>
  );
}

function ProfileView() {
  const { t } = useTranslation();
  const address = useParams().address ?? "";
  const validAddress = isProfileAddress(address);
  const profile = usePublicProfileQuery(address, validAddress);
  if (!validAddress) {
    return <Typography.Text>{t("profileView.notFound")}</Typography.Text>;
  }
  // A failed refetch (a follow made while the user's region is down refreshes
  // the profile) keeps the profile and the action's own error on screen.
  if (profile.data === undefined) {
    return profile.isError ? (
      <APIErrorAlert error={profile.error} />
    ) : (
      <Typography.Text>{t("profileView.loading")}</Typography.Text>
    );
  }
  return <ProfileContents profile={profile.data} />;
}
