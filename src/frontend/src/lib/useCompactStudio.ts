import { useEffect, useState } from "react";
export function useCompactStudio() {
  const [compact, setCompact] = useState(
    () => window.matchMedia("(max-width: 1199px)").matches,
  );
  useEffect(() => {
    const query = window.matchMedia("(max-width: 1199px)");
    const change = () => setCompact(query.matches);
    query.addEventListener("change", change);
    return () => query.removeEventListener("change", change);
  }, []);
  return compact;
}
