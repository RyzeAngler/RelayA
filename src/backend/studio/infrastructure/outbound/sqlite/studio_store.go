package sqlite

import (
	"database/sql"
	"errors"
)

type repositoryDB struct {
	db     *sql.DB // serial writer, including consistent read-modify-write transactions
	reader *sql.DB
}

// StudioStore wires each repository to the same writer and read-only snapshot
// pool. The turn and message writers also share the live reply cache.
type StudioStore struct {
	Projects  *ProjectsRepository
	Rooms     *RoomsRepository
	Messages  *MessagesRepository
	Runs      *RunsRepository
	Memory    *MemoryRepository
	Consensus *ConsensusRepository
	Rollovers *RolloverRepository
	Usage     *UsageRepository
	Services  *ServicesRepository
}

func NewStudioStore(writer, reader *sql.DB) (*StudioStore, error) {
	if writer == nil || reader == nil {
		return nil, errors.New("studio store requires writer and reader pools")
	}
	pools := repositoryDB{db: writer, reader: reader}
	messages := &MessagesRepository{repositoryDB: pools}
	runs, err := NewRunsRepository(writer, reader, messages)
	if err != nil {
		return nil, err
	}
	return &StudioStore{
		Projects: &ProjectsRepository{pools}, Rooms: &RoomsRepository{pools}, Messages: messages, Runs: runs,
		Memory: &MemoryRepository{pools}, Consensus: &ConsensusRepository{pools}, Rollovers: &RolloverRepository{pools},
		Usage: &UsageRepository{pools}, Services: &ServicesRepository{pools},
	}, nil
}
