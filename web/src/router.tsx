import { useSearchParams, type RouteObject } from "react-router-dom";
import { Layout } from "./components/Layout";
import { Activity } from "./pages/Activity";
import { ProjectAccess } from "./pages/ProjectAccess";
import { Feedback } from "./pages/Feedback";
import { Security } from "./pages/Security";
import { SecurityTokens } from "./pages/SecurityTokens";
import { SearchPage } from "./pages/Search";
import { VaultPage } from "./pages/Vault";
import { Versions } from "./pages/Versions";
import { Decisions } from "./pages/Decisions";
import { DocsApi, DocsConcepts, DocsLayout } from "./pages/Docs";
import { DocumentPage } from "./pages/DocumentPage";
import { GlobalBoard } from "./pages/GlobalBoard";
import { Heatmap } from "./pages/Heatmap";
import { Home } from "./pages/Home";
import { NotFound } from "./pages/NotFound";
import { ProjectBoard } from "./pages/ProjectBoard";
import { ProjectLayout } from "./pages/ProjectLayout";
import { ProjectRules } from "./pages/ProjectRules";
import { Roadmap } from "./pages/Roadmap";
import { RoundsPage } from "./pages/Rounds";
import { Rules } from "./pages/Rules";
import { SendoffPage } from "./pages/Sendoff";
import { Sessions } from "./pages/Sessions";
import { Todos } from "./pages/Todos";
import { Tokens } from "./pages/Tokens";

/** A round is over one project or over all: going from one to the other starts a new round. */
function TodoRounds() {
  const [params] = useSearchParams();
  return <RoundsPage key={params.get("project") ?? ""} todos />;
}

/* These paths are what the server's resolver returns as `url`; keep them exact. */
export const routes: RouteObject[] = [
  {
    path: "/",
    element: <Layout />,
    children: [
      { index: true, element: <Home /> },
      { path: "board", element: <GlobalBoard /> },
      { path: "heatmap", element: <Heatmap /> },
      { path: "heatmap/versions", element: <Versions /> },
      { path: "rounds", element: <RoundsPage /> },
      { path: "rounds/todos", element: <TodoRounds /> },
      { path: "sendoff", element: <SendoffPage /> },
      { path: "rules", element: <Rules /> },
      { path: "tokens", element: <Tokens /> },
      { path: "vault", element: <VaultPage /> },
      { path: "security", element: <Security /> },
      { path: "feedback", element: <Feedback /> },
      { path: "security/tokens", element: <SecurityTokens /> },
      { path: "search", element: <SearchPage /> },
      {
        path: "docs",
        element: <DocsLayout />,
        children: [
          { index: true, element: <DocsConcepts /> },
          { path: "api", element: <DocsApi /> },
        ],
      },
      {
        path: "p/:handle",
        element: <ProjectLayout />,
        children: [
          { index: true, element: <Roadmap /> },
          { path: "board", element: <ProjectBoard /> },
          { path: "decisions", element: <Decisions /> },
          { path: "todos", element: <Todos /> },
          { path: "activity", element: <Activity /> },
          { path: "document", element: <DocumentPage /> },
          { path: "sessions", element: <Sessions /> },
          { path: "rules", element: <ProjectRules /> },
          { path: "access", element: <ProjectAccess /> },
        ],
      },
      { path: "*", element: <NotFound /> },
    ],
  },
];
