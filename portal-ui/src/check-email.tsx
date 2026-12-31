import { MailOutlined } from "@ant-design/icons";
import { Button, Flex, Typography, theme } from "antd";
import { type ReactNode, useEffect, useRef } from "react";
import { Trans, useTranslation } from "react-i18next";

export interface CheckEmailTranslations {
  title: string;
  /** What is being sent, interpolating `email` inside `<strong>`. */
  sent: string;
  /** What to do when nothing arrives. */
  help: string;
  /** Asks whether the address is wrong, before the `correct` button. */
  wrongAddress: string;
  correct: string;
}

/**
 * Replaces a signup form once its request was accepted. The text is the same
 * for every address, so it never tells whether one is registered. It offers no
 * second send: a new link ends the one whose email is still on its way.
 */
export function CheckEmail({
  email,
  onCorrect,
  translations,
  children,
}: {
  email: string;
  /** Shows the form again, as it was filled in. */
  onCorrect: () => void;
  translations: CheckEmailTranslations;
  /** What to do with the email, when opening its link is not all. */
  children?: ReactNode;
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
        {t(translations.title)}
      </Typography.Title>
      <Typography.Text style={{ overflowWrap: "anywhere" }}>
        <Trans
          i18nKey={translations.sent}
          values={{ email }}
          components={{ strong: <strong /> }}
        />
      </Typography.Text>
      {children}
      <Typography.Text type="secondary">{t(translations.help)}</Typography.Text>
      <Typography.Text>
        {t(translations.wrongAddress)}{" "}
        <Button
          type="link"
          onClick={onCorrect}
          style={{ height: "auto", padding: 0 }}
        >
          {t(translations.correct)}
        </Button>
      </Typography.Text>
    </Flex>
  );
}
