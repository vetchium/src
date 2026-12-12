import {
  Button,
  Card,
  Empty,
  Flex,
  Form,
  Input,
  List,
  Select,
  Typography,
} from "antd";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { usePreferences } from "../../app/PreferencesContext";
import { regionTable } from "../../app/regions";
import { APIErrorAlert } from "../../components/common/APIErrorAlert";
import { ProfileAvatar } from "../../components/common/ProfileAvatar";
import { regionName } from "../regions/names";
import { FollowButton } from "./FollowButton";
import { isSearchable, useUserSearchQuery } from "./queries";
import { useDebouncedValue } from "./useDebouncedValue";

/** How long a pause in typing starts the search. */
const typingPause = 300;

/**
 * Finds Hub users in one region and follows them from the results
 * (PST-UI-033). The region and the words live in the page's URL, so the
 * caller owns them.
 */
export function UserSearch({
  region,
  text,
  onRegionChange,
  onTextChange,
}: {
  region: string;
  text: string;
  onRegionChange: (tenantId: string) => void;
  onTextChange: (text: string) => void;
}) {
  const { t } = useTranslation();
  const { language } = usePreferences();
  const regionID = useId();
  const textID = useId();
  const settled = useDebouncedValue(text, typingPause);
  const searchable = isSearchable(settled);
  const query = useUserSearchQuery(region, settled);
  const users = query.data?.pages.flatMap((page) => page.users) ?? [];
  // The previous results stay while the next search loads; they belong to the
  // text only once it has settled.
  const shown = searchable && isSearchable(text);
  return (
    <Card title={t("followingPage.search.title")}>
      <Flex vertical gap="middle">
        <Form layout="vertical" component="div">
          <Flex gap="middle" wrap>
            <Form.Item
              label={t("followingPage.search.region")}
              htmlFor={regionID}
              style={{ flex: "1 1 14rem", marginBottom: 0 }}
            >
              <Select
                id={regionID}
                value={region}
                onChange={onRegionChange}
                options={regionTable.regions.map((entry) => ({
                  value: entry.tenantId,
                  label: regionName(t, entry, language),
                }))}
              />
            </Form.Item>
            <Form.Item
              label={t("followingPage.search.label")}
              htmlFor={textID}
              style={{ flex: "2 1 18rem", marginBottom: 0 }}
            >
              <Input
                id={textID}
                value={text}
                allowClear
                maxLength={64}
                placeholder={t("followingPage.search.placeholder")}
                onChange={(event) => onTextChange(event.target.value)}
              />
            </Form.Item>
          </Flex>
        </Form>
        {!isSearchable(text) ? (
          <Typography.Text type="secondary">
            {t("followingPage.search.hint")}
          </Typography.Text>
        ) : null}
        {shown && query.isError ? <APIErrorAlert error={query.error} /> : null}
        {shown && !query.isError ? (
          <List
            loading={query.isPending || query.isPlaceholderData}
            dataSource={users}
            rowKey={(user) => user.handle}
            locale={{
              emptyText: (
                <Empty
                  image={Empty.PRESENTED_IMAGE_SIMPLE}
                  description={t("followingPage.search.empty")}
                />
              ),
            }}
            renderItem={(user) => (
              <List.Item>
                <Flex gap="middle" align="center" wrap className="full-width">
                  <ProfileAvatar
                    size={40}
                    displayName={user.display_name}
                    src={user.picture_url}
                  />
                  <Flex vertical style={{ flex: "1 1 12rem", minWidth: 0 }}>
                    <Typography.Text style={{ overflowWrap: "anywhere" }}>
                      {user.display_name}
                    </Typography.Text>
                    <Link
                      to={`/u/${user.handle}`}
                      style={{ overflowWrap: "anywhere" }}
                    >
                      @{user.alias ?? user.handle}
                    </Link>
                  </Flex>
                  <FollowButton
                    handle={user.handle}
                    state={user.relationship}
                  />
                </Flex>
              </List.Item>
            )}
            loadMore={
              query.hasNextPage ? (
                <Flex justify="center">
                  <Button
                    loading={query.isFetchingNextPage}
                    onClick={() => void query.fetchNextPage()}
                  >
                    {t("posts.more")}
                  </Button>
                </Flex>
              ) : null
            }
          />
        ) : null}
      </Flex>
    </Card>
  );
}
