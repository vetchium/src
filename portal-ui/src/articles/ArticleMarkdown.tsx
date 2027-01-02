import { Spin } from "antd";
import { Component, lazy, type ReactNode, Suspense } from "react";
import type { ArticleImage } from "typespec/hub/articles/articles";
import type { ArticleMarkdownSettings } from "./options.ts";

/** The words the rendered text shows, from the portal's translations. */
export type ArticleMarkdownLabels = ArticleMarkdownSettings["labels"] & {
  imageDeleted: string;
  diagram: string;
};

export interface ArticleMarkdownProps {
  source: string;
  /** The active images that the text names, with signed URLs (ART-IMG-007). */
  images: ArticleImage[];
  /** Keeps the footnote IDs of two texts apart, such as the Article's ID. */
  idPrefix: string;
  /** Keep this object between renders: a new one parses the text again. */
  labels: ArticleMarkdownLabels;
  /** Links show where they lead and cannot be followed (MOD-UI-008). */
  linksInactive?: boolean;
  onImageError?: () => void;
}

// The Markdown libraries load with the first Article text, so no other page
// carries them.
const Content = lazy(() => import("./ArticleMarkdownContent.tsx"));

/** Shows the source of a text that cannot render, such as one nested too deep
 * or one whose libraries did not load, and never breaks the page around it
 * (ART-MD-006). A changed text renders again. */
class SourceOnError extends Component<
  { source: string; children: ReactNode },
  { failed: boolean; source: string }
> {
  override state = { failed: false, source: this.props.source };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  static getDerivedStateFromProps(
    { source }: { source: string },
    state: { failed: boolean; source: string },
  ) {
    return source === state.source ? null : { failed: false, source };
  }

  override render() {
    return this.state.failed ? (
      <div style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}>
        {this.props.source}
      </div>
    ) : (
      this.props.children
    );
  }
}

export function ArticleMarkdown(props: ArticleMarkdownProps) {
  return (
    <SourceOnError source={props.source}>
      <Suspense fallback={<Spin />}>
        <Content {...props} />
      </Suspense>
    </SourceOnError>
  );
}
