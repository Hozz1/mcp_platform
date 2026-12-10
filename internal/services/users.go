package services

import (
	"context"

	"sprint1/domain"
)

type usersRepo interface {
	Create(ctx context.Context, name string) (*domain.User, error)
	GetByID(ctx context.Context, id int64) (*domain.User, error)
	GetByUsername(ctx context.Context, username string) (*domain.User, error)
}

type UserService struct {
	repo usersRepo
}

func NewUserRepo(repo usersRepo) *UserService {
	return &UserService{repo: repo}
}

func (r *UserService) Create(ctx context.Context, name string) (*domain.User, error) {
	return r.repo.Create(ctx, name)
}

func (r *UserService) GetByID(ctx context.Context, id int64) (*domain.User, error) {
	return r.repo.GetByID(ctx, id)
}

func (r *UserService) GetByUsername(ctx context.Context, name string) (*domain.User, error) {
	return r.repo.GetByUsername(ctx, name)
}
