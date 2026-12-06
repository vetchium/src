import {
  BgColorsOutlined,
  DownOutlined,
  GlobalOutlined,
  LogoutOutlined,
  MenuFoldOutlined,
  MenuOutlined,
  MenuUnfoldOutlined,
  MoonOutlined,
  SunOutlined,
  UserOutlined,
} from "@ant-design/icons";
import {
  Alert,
  App,
  Avatar,
  Button,
  ColorPicker,
  type ColorPickerProps,
  Divider,
  Drawer,
  Dropdown,
  Flex,
  Grid,
  Layout,
  Menu,
  Select,
  Spin,
  Switch,
  Tag,
  Tooltip,
  Typography,
  theme,
} from "antd";
import type { ItemType } from "antd/es/menu/interface.js";
import type { ReactNode } from "react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, Navigate, Outlet, useLocation, useNavigate } from "react-router";
import {
  frontendLocaleOptions,
  languageName,
  type PortalLocaleConfiguration,
  shortLanguageName,
} from "./localization";
import { usePendingOperations } from "./pending-operations";
import { isUsablePrimaryColor, usePreferences } from "./preferences";

const { Content, Footer, Header, Sider } = Layout;

/**
 * The signed-in person's own pages, shown in a header menu that also holds
 * sign-out. Item keys are routes.
 */
export interface AccountMenu {
  /** Names the signed-in person, such as their address. */
  label: string;
  /** Shown in place of the generic person icon, such as their picture. */
  avatar?: ReactNode;
  items: ItemType[];
}

// Routes start with "/", so this key never collides with a page.
const signOutKey = "sign-out";

function PrimaryColorPicker() {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const preferences = usePreferences();
  const [pickerOpen, setPickerOpen] = useState(false);
  const [tooltipOpen, setTooltipOpen] = useState(false);
  // Follows the picker even while it rests on a color too light to apply,
  // and keeps the picker's hue when it is dragged to gray.
  const [draft, setDraft] = useState<ColorPickerProps["value"]>(null);
  const [draftTooLight, setDraftTooLight] = useState(false);
  if (preferences.primaryColorPresets.length === 0) return null;
  const choose = (color: string) => {
    setDraft(color);
    setDraftTooLight(false);
    preferences.setPrimaryColor(color);
  };
  return (
    <ColorPicker
      trigger="click"
      placement="bottomRight"
      disabledAlpha
      disabledFormat
      value={draft ?? preferences.primaryColor}
      onOpenChange={(open) => {
        setPickerOpen(open);
        setDraft(null);
        setDraftTooLight(false);
      }}
      onChange={(color) => {
        const hex = color.toHexString().toLowerCase();
        setDraft(color);
        setDraftTooLight(!isUsablePrimaryColor(hex));
        preferences.setPrimaryColor(hex);
      }}
      panelRender={(_panel, { components: { Picker } }) => (
        <Flex vertical gap="small">
          <Flex
            wrap
            gap="small"
            role="group"
            aria-label={t("theme.primaryColorPresetsLabel")}
          >
            {preferences.primaryColorPresets.map((color) => (
              <Button
                key={color}
                shape="circle"
                aria-label={color}
                aria-pressed={color === preferences.primaryColor}
                onClick={() => choose(color)}
                style={{
                  background: color,
                  borderColor:
                    color === preferences.primaryColor
                      ? token.colorText
                      : color,
                  borderWidth: token.lineWidthBold,
                }}
              />
            ))}
          </Flex>
          <Divider size="small" />
          <Picker />
          {draftTooLight ? (
            // Wraps within the picker's width instead of widening the panel.
            <Typography.Text
              type="secondary"
              style={{ width: 0, minWidth: "100%" }}
            >
              {t("theme.primaryColorTooLight")}
            </Typography.Text>
          ) : null}
        </Flex>
      )}
    >
      {/* A tooltip opening with the picker covers it and, on a phone,
          overflows the viewport. */}
      <Tooltip
        title={t("theme.primaryColorLabel")}
        open={tooltipOpen && !pickerOpen}
        onOpenChange={setTooltipOpen}
      >
        <Button
          type="text"
          shape="circle"
          icon={<BgColorsOutlined style={{ color: token.colorPrimary }} />}
          aria-label={t("theme.primaryColorLabel")}
        />
      </Tooltip>
    </ColorPicker>
  );
}

/**
 * Menu keys are paths. Each leaf label becomes a real link, so a modified
 * click, a middle click, and "Open in new tab" work; a plain click is left to
 * the menu's own handler, which holds back while an operation is pending.
 */
function withLinks(items: ItemType[] | undefined): ItemType[] | undefined {
  return items?.map((item) => {
    if (
      item === null ||
      item.type !== undefined ||
      "children" in item ||
      typeof item.key !== "string" ||
      !item.key.startsWith("/")
    ) {
      return item;
    }
    return {
      ...item,
      label: (
        <Link
          to={item.key}
          onClick={(event) => {
            if (!opensElsewhere(event)) event.preventDefault();
          }}
        >
          {item.label}
        </Link>
      ),
    };
  });
}

/** A click the browser treats as "open elsewhere". */
function opensElsewhere(event: {
  metaKey: boolean;
  ctrlKey: boolean;
  shiftKey: boolean;
  altKey: boolean;
}): boolean {
  return event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;
}

export function HeaderControls<Locale extends string = string>({
  localization,
  onSignOut,
  onSelectLanguage,
  languagePending = false,
  account,
  accountSelectedKey,
  onNavigate,
}: {
  localization: PortalLocaleConfiguration<Locale>;
  onSignOut?: () => void;
  onSelectLanguage?: (language: Locale) => Promise<void>;
  languagePending?: boolean;
  account?: AccountMenu;
  accountSelectedKey?: string;
  onNavigate?: (path: string) => void;
}) {
  const { t } = useTranslation();
  const { message } = App.useApp();
  const screens = Grid.useBreakpoint();
  const preferences = usePreferences(localization);
  const compact = screens.sm !== true;

  const selectLanguage = async (language: Locale) => {
    if (
      !preferences.supportedLocales.includes(language) ||
      language === preferences.language
    )
      return;
    try {
      await onSelectLanguage?.(language);
      preferences.setLanguage(language);
    } catch {
      void message.error(t("language.changeError"));
    }
  };

  return (
    <Flex gap="small" align="center" wrap={false}>
      <Select<Locale>
        value={preferences.language}
        aria-label={t("language.selectorLabel")}
        loading={languagePending}
        prefix={<GlobalOutlined />}
        placement="bottomRight"
        popupMatchSelectWidth={false}
        style={{ width: compact ? 88 : 160 }}
        options={frontendLocaleOptions(preferences.supportedLocales)}
        labelRender={({ value }) =>
          compact
            ? shortLanguageName(value as Locale)
            : languageName(value as Locale)
        }
        onChange={(language) => void selectLanguage(language)}
      />
      <Tooltip title={t("theme.toggleLabel")}>
        <Switch
          checked={preferences.themeMode === "dark"}
          checkedChildren={<MoonOutlined />}
          unCheckedChildren={<SunOutlined />}
          aria-label={t("theme.toggleLabel")}
          onChange={preferences.toggleTheme}
        />
      </Tooltip>
      <PrimaryColorPicker />
      {onSignOut === undefined ? null : account !== undefined ? (
        <Dropdown
          trigger={["click"]}
          placement="bottomRight"
          menu={{
            selectedKeys:
              accountSelectedKey === undefined ? [] : [accountSelectedKey],
            items: [
              ...account.items,
              ...(account.items.length === 0
                ? []
                : [{ type: "divider" } as const]),
              {
                key: signOutKey,
                icon: <LogoutOutlined />,
                label: t("shell.logout"),
              },
            ],
            onClick: ({ key }) =>
              key === signOutKey ? onSignOut() : onNavigate?.(key),
          }}
        >
          <Button
            type="text"
            shape={compact ? "circle" : undefined}
            icon={account.avatar ?? <UserOutlined />}
            aria-label={t("shell.accountMenu", { account: account.label })}
          >
            {compact ? null : (
              <Flex align="center" gap="small" wrap={false}>
                <Typography.Text ellipsis style={{ maxWidth: 220 }}>
                  {account.label}
                </Typography.Text>
                <DownOutlined />
              </Flex>
            )}
          </Button>
        </Dropdown>
      ) : (
        <Tooltip title={t("shell.logout")}>
          <Button
            type="text"
            shape={compact ? "circle" : undefined}
            icon={<LogoutOutlined />}
            aria-label={t("shell.logout")}
            onClick={onSignOut}
          >
            {compact ? null : t("shell.logout")}
          </Button>
        </Tooltip>
      )}
    </Flex>
  );
}

export function AppHeader<Locale extends string = string>({
  homePath = "/",
  localization,
  onNavigateHome,
  onOpenNavigation,
  onToggleNavigation,
  navigationCollapsed = false,
  onSignOut,
  portalTag = false,
  onSelectLanguage,
  languagePending,
  account,
  accountSelectedKey,
  onNavigate,
}: {
  homePath?: string;
  localization: PortalLocaleConfiguration<Locale>;
  onNavigateHome?: () => void;
  onOpenNavigation?: () => void;
  /** Collapses or expands the sidebar to icons; shown from `lg`, where the
   * sidebar is always in view. */
  onToggleNavigation?: () => void;
  navigationCollapsed?: boolean;
  onSignOut?: () => void;
  portalTag?: boolean;
  onSelectLanguage?: (language: Locale) => Promise<void>;
  languagePending?: boolean;
  account?: AccountMenu;
  accountSelectedKey?: string;
  onNavigate?: (path: string) => void;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const screens = Grid.useBreakpoint();
  const { token } = theme.useToken();
  const compactBrand = screens.sm !== true;
  return (
    <Header
      style={{
        height: 64,
        paddingInline: compactBrand ? 12 : 24,
        lineHeight: "normal",
        background: token.colorBgContainer,
        borderBottom: `1px solid ${token.colorBorderSecondary}`,
      }}
    >
      <Flex
        align="center"
        justify="space-between"
        gap="small"
        wrap={false}
        style={{
          width: "100%",
          maxWidth: 1440,
          height: "100%",
          margin: "0 auto",
        }}
      >
        <Flex align="center" gap={4} wrap={false}>
          {screens.lg !== true && onOpenNavigation !== undefined ? (
            <Tooltip title={t("navigation.openMenu")}>
              <Button
                type="text"
                shape="circle"
                icon={<MenuOutlined />}
                aria-label={t("navigation.openMenu")}
                onClick={onOpenNavigation}
              />
            </Tooltip>
          ) : null}
          {screens.lg === true && onToggleNavigation !== undefined ? (
            <Tooltip title={t("navigation.menu")}>
              <Button
                type="text"
                shape="circle"
                icon={
                  navigationCollapsed ? (
                    <MenuUnfoldOutlined />
                  ) : (
                    <MenuFoldOutlined />
                  )
                }
                aria-label={t("navigation.menu")}
                aria-expanded={!navigationCollapsed}
                onClick={onToggleNavigation}
              />
            </Tooltip>
          ) : null}
          <Button
            type="text"
            size="large"
            aria-label={t("shell.homeLabel")}
            style={{ height: 48, paddingInline: compactBrand ? 4 : 8 }}
            onClick={() =>
              onNavigateHome === undefined
                ? navigate(homePath)
                : onNavigateHome()
            }
          >
            <Flex align="center" gap="small" wrap={false}>
              <Avatar
                shape="square"
                size={32}
                style={{
                  background: token.colorPrimary,
                  color: token.colorTextLightSolid,
                  fontWeight: token.fontWeightStrong,
                }}
              >
                {t("shell.monogram")}
              </Avatar>
              {compactBrand ? null : (
                <>
                  <Typography.Text
                    strong
                    style={{ fontSize: token.fontSizeLG }}
                  >
                    {t("shell.brand")}
                  </Typography.Text>
                  {portalTag ? (
                    <Tag
                      color={token.colorPrimary}
                      variant="filled"
                      style={{ marginInlineEnd: 0 }}
                    >
                      {t("shell.portal")}
                    </Tag>
                  ) : null}
                </>
              )}
            </Flex>
          </Button>
        </Flex>
        <HeaderControls
          localization={localization}
          onSignOut={onSignOut}
          onSelectLanguage={onSelectLanguage}
          languagePending={languagePending}
          account={account}
          accountSelectedKey={accountSelectedKey}
          onNavigate={onNavigate}
        />
      </Flex>
    </Header>
  );
}

export function PortalShell<Locale extends string>({
  localization,
  navigationItems,
  selectedKey,
  onSignOut,
  portalTag,
  onSelectLanguage,
  languagePending,
  banner,
  pinnedNavigationItems,
  navigationHeader,
  account,
}: {
  localization: PortalLocaleConfiguration<Locale>;
  navigationItems: ItemType[];
  selectedKey: string;
  onSignOut: () => Promise<void>;
  portalTag?: boolean;
  onSelectLanguage?: (language: Locale) => Promise<void>;
  languagePending?: boolean;
  /** Rendered above every routed page, for notices the portal must not hide
   * behind a particular route. */
  banner?: ReactNode;
  /** Shown first in the sidebar and the drawer, above `navigationHeader`,
   * for pages that stay in reach whatever the header selects. */
  pinnedNavigationItems?: ItemType[];
  /** Rendered above the navigation menu, in the sidebar and the drawer. */
  navigationHeader?: ReactNode;
  /** Replaces the sign-out button with a menu of the person's own pages. */
  account?: AccountMenu;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const screens = Grid.useBreakpoint();
  const { token } = theme.useToken();
  const { message } = App.useApp();
  const { pending } = usePendingOperations();
  const [navigationOpen, setNavigationOpen] = useState(false);
  // Not persisted: the choice is a per-visit way to focus on the content.
  const [collapsed, setCollapsed] = useState(false);
  const heldBack = () => {
    if (!pending) return false;
    void message.warning(t("shell.operationInProgress"));
    return true;
  };
  const navigateFromMenu = (path: string) => {
    if (heldBack()) return;
    setNavigationOpen(false);
    navigate(path);
  };
  const signOut = async () => {
    if (heldBack()) return;
    await onSignOut();
    navigate("/login", { replace: true });
  };
  // An inline Menu's own edge ends with the menu, so the Sider draws the line.
  // Transparent rather than none, so that the items keep their width.
  const menuStyle = { borderInlineEndColor: "transparent" };
  const renderNavigation = (iconsOnly: boolean) => (
    <>
      {pinnedNavigationItems === undefined ||
      pinnedNavigationItems.length === 0 ? null : (
        <>
          <Menu
            mode="inline"
            inlineCollapsed={iconsOnly}
            style={menuStyle}
            selectedKeys={[selectedKey]}
            items={withLinks(pinnedNavigationItems)}
            onClick={({ key, domEvent }) => {
              if (!opensElsewhere(domEvent)) navigateFromMenu(key);
            }}
          />
          <Divider size="small" />
        </>
      )}
      {navigationHeader === undefined || iconsOnly ? null : (
        <div className="shell-navigation-header">{navigationHeader}</div>
      )}
      <Menu
        mode="inline"
        inlineCollapsed={iconsOnly}
        style={menuStyle}
        selectedKeys={[selectedKey]}
        items={withLinks(navigationItems)}
        onClick={({ key, domEvent }) => {
          if (!opensElsewhere(domEvent)) navigateFromMenu(key);
        }}
      />
    </>
  );
  const navigation = renderNavigation(false);
  return (
    <Layout className="app-layout">
      <title>{t("shell.documentTitle")}</title>
      <AppHeader
        localization={localization}
        onNavigateHome={() => navigateFromMenu("/")}
        onOpenNavigation={() => setNavigationOpen(true)}
        onToggleNavigation={() => setCollapsed((current) => !current)}
        navigationCollapsed={collapsed}
        onSignOut={() => void signOut()}
        portalTag={portalTag}
        onSelectLanguage={onSelectLanguage}
        languagePending={languagePending}
        account={account}
        accountSelectedKey={selectedKey}
        onNavigate={navigateFromMenu}
      />
      <Drawer
        title={t("navigation.menu")}
        placement="left"
        size={280}
        open={screens.lg !== true && navigationOpen}
        styles={{
          section: { background: token.colorBgContainer },
          body: { padding: 0 },
        }}
        onClose={() => setNavigationOpen(false)}
      >
        {navigation}
      </Drawer>
      <Layout>
        {screens.lg === true ? (
          // Not themeMode: the dark variant is a fixed navy, while the light
          // one follows the active palette in both modes.
          <Sider
            theme="light"
            width={232}
            collapsedWidth={64}
            collapsed={collapsed}
            trigger={null}
          >
            {renderNavigation(collapsed)}
            {/* Over the content, not a border of the Sider, which would take
                a pixel from what the navigation holds. */}
            <div
              aria-hidden
              style={{
                position: "absolute",
                insetBlock: 0,
                insetInlineEnd: 0,
                pointerEvents: "none",
                borderInlineEnd: `${token.lineWidth}px ${token.lineType} ${token.colorSplit}`,
              }}
            />
          </Sider>
        ) : null}
        <Flex
          component={Content}
          className="app-content"
          orientation="vertical"
        >
          {banner}
          <Outlet />
        </Flex>
      </Layout>
      <Footer>
        <Flex justify="center">
          <Typography.Text type="secondary">
            {t("shell.footer")}
          </Typography.Text>
        </Flex>
      </Footer>
    </Layout>
  );
}

export function PublicShell<Locale extends string>({
  homePath = "/",
  localization,
  guardNavigation = false,
  verticallyCentered = false,
  portalTag = false,
}: {
  homePath?: string;
  localization: PortalLocaleConfiguration<Locale>;
  guardNavigation?: boolean;
  verticallyCentered?: boolean;
  portalTag?: boolean;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { message } = App.useApp();
  const { pending } = usePendingOperations();
  const navigateHome = () => {
    if (guardNavigation && pending) {
      void message.warning(t("shell.operationInProgress"));
      return;
    }
    navigate(homePath);
  };
  return (
    <Layout className="app-layout">
      <title>{t("shell.documentTitle")}</title>
      <AppHeader
        homePath={homePath}
        localization={localization}
        onNavigateHome={guardNavigation ? navigateHome : undefined}
        portalTag={portalTag}
      />
      <Flex
        component={Content}
        className="public-content"
        align={verticallyCentered ? "center" : undefined}
        justify="center"
      >
        <Outlet />
      </Flex>
      <Footer>
        <Flex justify="center">
          <Typography.Text type="secondary">
            {t("shell.footer")}
          </Typography.Text>
        </Flex>
      </Footer>
    </Layout>
  );
}

interface LoadableIdentity {
  isPending: boolean;
  isError: boolean;
  refetch: () => unknown;
}

export function ProtectedRoute({
  authenticated,
  identity,
  omitRootReturnTo = false,
}: {
  authenticated: boolean;
  identity: LoadableIdentity;
  omitRootReturnTo?: boolean;
}) {
  const { t } = useTranslation();
  const location = useLocation();
  if (!authenticated) {
    const returnTo = `${location.pathname}${location.search}`;
    const destination =
      omitRootReturnTo && returnTo === "/"
        ? "/login"
        : `/login?returnTo=${encodeURIComponent(returnTo)}`;
    return <Navigate replace to={destination} />;
  }
  if (identity.isPending) return <Spin fullscreen size="large" />;
  if (identity.isError) {
    return (
      <Flex className="route-error" vertical gap="middle">
        <Alert type="error" title={t("common.loadError")} />
        <Button onClick={() => void identity.refetch()}>
          {t("common.retry")}
        </Button>
      </Flex>
    );
  }
  return <Outlet />;
}

export function RecentAuthenticationRoute({
  authenticatedAt,
}: {
  authenticatedAt: string | undefined;
}) {
  const location = useLocation();
  if (authenticatedAt === undefined) return <Spin fullscreen size="large" />;
  const timestamp = Date.parse(authenticatedAt);
  if (!Number.isFinite(timestamp) || Date.now() - timestamp >= 4 * 60 * 1000) {
    const returnTo = `${location.pathname}${location.search}`;
    return (
      <Navigate
        replace
        to={`/reauthenticate?returnTo=${encodeURIComponent(returnTo)}`}
      />
    );
  }
  return <Outlet />;
}

export function ReauthenticationAlert(): ReactNode {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const location = useLocation();
  const { message } = App.useApp();
  const { pending } = usePendingOperations();
  const signInAgain = () => {
    if (pending) {
      void message.warning(t("shell.operationInProgress"));
      return;
    }
    const returnTo = `${location.pathname}${location.search}`;
    navigate(`/reauthenticate?returnTo=${encodeURIComponent(returnTo)}`, {
      replace: true,
    });
  };
  return (
    <Alert
      type="warning"
      showIcon
      title={t("reauthentication.title")}
      description={t("reauthentication.description")}
      action={
        <Button size="small" disabled={pending} onClick={signInAgain}>
          {t("reauthentication.action")}
        </Button>
      }
    />
  );
}

/**
 * The right-hand action panel of a two-column page. From `lg` it stays in view
 * while the page scrolls, scrolling inside itself when taller than the window;
 * below `lg` it flows after the page content.
 */
export function SidePanel({ children }: { children: ReactNode }): ReactNode {
  const screens = Grid.useBreakpoint();
  // CSS sticky, not Affix: Affix repositions the panel from a scroll handler
  // one frame after each scroll, so a press landing just after the page
  // scrolls a button into view can be released beside it. One element at
  // every width keeps the panel's state when the breakpoint changes.
  return (
    <div className={screens.lg ? "side-panel" : undefined}>{children}</div>
  );
}
