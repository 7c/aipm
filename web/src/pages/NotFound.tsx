import { Link } from "react-router-dom";
import { Empty, TAP } from "../components/ui";

export function NotFound() {
  return (
    <Empty title="Nothing at this address" doodle="lost">
      <Link to="/" className={`font-medium text-accent underline ${TAP}`} data-testid="back-home">
        Back to all projects
      </Link>
    </Empty>
  );
}
