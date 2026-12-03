import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { Loading, QueryError } from "../../components/ui";
import type { RoomDetail } from "../../types/studio";
import { MessageTimeline } from "./MessageTimeline";
import { RoomComposer } from "./RoomComposer";

export function SessionChat({
  detail,
  diff,
}: {
  detail: RoomDetail;
  diff: () => void;
}) {
  const roomID = detail.room.id;
  const messages = useQuery(studioQueries.messages(roomID));
  return (
    <section className="v3-chat-view" aria-label="会话对话">
      {messages.isError ? (
        <QueryError
          error={messages.error}
          retry={() => void messages.refetch()}
        />
      ) : messages.isPending ? (
        <Loading />
      ) : (
        <MessageTimeline
          messages={messages.data.messages ?? []}
          agents={detail.agents}
          onDiff={diff}
        />
      )}
      <RoomComposer roomID={roomID} agents={detail.agents} />
    </section>
  );
}
