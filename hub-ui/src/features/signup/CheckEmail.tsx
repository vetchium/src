import { MailOutlined } from "@ant-design/icons";
import { Button, Flex, Typography, theme } from "antd";
import { useEffect, useRef } from "react";
import { Trans, useTranslation } from "react-i18next";
import { Link } from "react-router";

/** Replaces the signup form once a request was accepted. It never says
 * whether the address could be used. It offers no second send: a new link
 * ends the one whose email is still on its way. */
export function CheckEmail({
  email,
  location,
  onDifferentEmail,
}: {
  email: string;
  location: string;
  onDifferentEmail: () => void;
}) {
  const { t } = useTranslation();
  const { token } = theme.useToken();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []);
  return (
    <Flex vertical gap="middle">
      <MailOutlined
        aria-hidden
        style={{
          alignSelf: "flex-start",
          fontSize: token.fontSizeHeading2,
          color: token.colorPrimary,
        }}
      />
      <Typography.Title
        ref={heading}
        tabIndex={-1}
        level={1}
        style={{ margin: 0, outline: "none" }}
      >
        {t("signup.sentTitle")}
      </Typography.Title>
      <Typography.Text style={{ overflowWrap: "anywhere" }}>
        <Trans
          i18nKey="signup.sentBody"
          values={{ email }}
          components={{ strong: <strong /> }}
        />
      </Typography.Text>
      <Typography.Text>{t("signup.sentHelp")}</Typography.Text>
      <Typography.Text type="secondary">
        {t("signup.stored", { location: t(`location.${location}`) })}
      </Typography.Text>
      <Button style={{ alignSelf: "flex-start" }} onClick={onDifferentEmail}>
        {t("signup.differentEmail")}
      </Button>
      <Link to="/login">{t("common.backToSignin")}</Link>
    </Flex>
  );
}
