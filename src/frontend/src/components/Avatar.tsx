import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { desktopApi } from "../api/desktopApi";

export function Avatar({
  name,
  src,
  size = "medium",
}: {
  name: string;
  src?: string | null;
  size?: "small" | "medium" | "large";
}) {
  const [url, setUrl] = useState<string>();
  const avatar = useQuery({
    queryKey: ["avatar", src],
    queryFn: ({ signal }) => desktopApi.getAvatar(src!, signal),
    enabled: Boolean(src),
    staleTime: Infinity,
    retry: false,
  });
  useEffect(() => {
    if (!avatar.data) {
      setUrl(undefined);
      return;
    }
    const objectUrl = URL.createObjectURL(avatar.data);
    setUrl(objectUrl);
    return () => URL.revokeObjectURL(objectUrl);
  }, [avatar.data]);
  return (
    <span className={`avatar avatar-${size}`} aria-label={name || "本机身份"}>
      {url ? (
        <img src={url} alt="" onError={() => setUrl(undefined)} />
      ) : (
        [...(name.trim() || "R")][0]
      )}
    </span>
  );
}
