import { Alert, Card, Flex, Typography } from "antd";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, Navigate } from "react-router";
import { DefaultPlan, entitlements } from "typespec/orgs/subscriptions/plans";
import { paths } from "../app/paths";
import { regionTable } from "../app/regions";
import { useAuth } from "../auth/AuthContext";
import { SignupRequestForm } from "../features/signup/SignupRequestForm";

const free = entitlements[DefaultPlan];

const signupOpen = regionTable.tenants.some(
  (region) => region.orgSignupEnabled,
);

export function SignupPage() {
  const { authenticated } = useAuth();
  if (authenticated) return <Navigate replace to={paths.home} />;
  return <SignupFlow />;
}

function SignupFlow() {
  const { t } = useTranslation();
  const [sent, setSent] = useState(false);

  return (
    <Card className="setup-card">
      <title>{t("signup.documentTitle")}</title>
      <Flex orientation="vertical" gap="large">
        {sent ? null : (
          <div>
            <Typography.Title level={1} style={{ marginTop: 0 }}>
              {t("signup.title")}
            </Typography.Title>
            <Typography.Text type="secondary">
              {t("signup.description")} {t("signup.requester")}
            </Typography.Text>
          </div>
        )}
        {signupOpen ? (
          <SignupRequestForm onSent={() => setSent(true)} />
        ) : (
          <Alert type="info" showIcon title={t("signup.noRegions")} />
        )}
        {sent ? null : (
          <Flex orientation="vertical" gap="small">
            {signupOpen ? (
              <Typography.Text type="secondary" data-testid="signup-plan">
                {t("signup.startingPlan", {
                  users: free.maxUsers,
                  openings: free.openingsPerYear,
                })}
              </Typography.Text>
            ) : null}
            <Typography.Text>
              {t("signup.haveAccount")}{" "}
              <Link to={paths.login}>{t("signup.signIn")}</Link>
            </Typography.Text>
          </Flex>
        )}
      </Flex>
    </Card>
  );
}
