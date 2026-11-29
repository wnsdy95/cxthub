package sessionrecords

// ContentVersion names what the readers make of the same records: which
// lines they convert and how the codecs mark them. It changes whenever a
// reader turns the same records into other events, and it is part of the
// content epoch, so a change makes every session's conversation be built
// once more.
//
// content-2: a Claude Code record is marked by who wrote it (the person, the
// tool, or another agent), the messages Claude Code queued while the agent
// worked are read with the record after them, a message from another Claude
// session is kept as a stub, a tool result keeps the mark that the tool
// refused or failed the call, and a session written into several files is
// read as one.
const ContentVersion = "content-2"
