package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type personalMenuRepository struct {
	db *sql.DB
}

func NewPersonalMenuRepository(db *sql.DB) service.PersonalMenuRepository {
	return &personalMenuRepository{db: db}
}

// Avoid loading private content (especially the image) for sidebar and management lists.
func (r *personalMenuRepository) List(ctx context.Context) ([]service.PersonalMenuSummary, error) {
	rows, err := r.db.QueryContext(ctx, `
        SELECT id, title, icon, audience, mode, sort_order, enabled
        FROM personal_menu_items ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]service.PersonalMenuSummary, 0)
	for rows.Next() {
		var item service.PersonalMenuSummary
		if err := rows.Scan(&item.ID, &item.Title, &item.Icon, &item.Audience, &item.Mode, &item.SortOrder, &item.Enabled); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *personalMenuRepository) GetByID(ctx context.Context, id int64) (*service.PersonalMenuItem, error) {
	var item service.PersonalMenuItem
	err := r.db.QueryRowContext(ctx, `
        SELECT id, title, icon, audience, mode, sort_order, enabled, content, url, copy_text, image_data
        FROM personal_menu_items WHERE id = $1`, id).
		Scan(&item.ID, &item.Title, &item.Icon, &item.Audience, &item.Mode, &item.SortOrder, &item.Enabled,
			&item.Content, &item.URL, &item.CopyText, &item.ImageData)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrPersonalMenuNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *personalMenuRepository) Create(ctx context.Context, m *service.PersonalMenuItem) error {
	return r.db.QueryRowContext(ctx, `
        INSERT INTO personal_menu_items
            (title, icon, audience, mode, sort_order, enabled, content, url, copy_text, image_data)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
		m.Title, m.Icon, m.Audience, m.Mode, m.SortOrder, m.Enabled, m.Content, m.URL, m.CopyText, m.ImageData).Scan(&m.ID)
}

func (r *personalMenuRepository) Update(ctx context.Context, m *service.PersonalMenuItem) error {
	result, err := r.db.ExecContext(ctx, `
        UPDATE personal_menu_items
        SET title=$1, icon=$2, audience=$3, mode=$4, sort_order=$5, enabled=$6,
            content=$7, url=$8, copy_text=$9, image_data=$10, updated_at=NOW()
        WHERE id=$11`,
		m.Title, m.Icon, m.Audience, m.Mode, m.SortOrder, m.Enabled, m.Content, m.URL, m.CopyText, m.ImageData, m.ID)
	return personalMenuWriteResult(result, err)
}

func (r *personalMenuRepository) SetEnabled(ctx context.Context, id int64, enabled bool) error {
	result, err := r.db.ExecContext(ctx, "UPDATE personal_menu_items SET enabled=$1, updated_at=NOW() WHERE id=$2", enabled, id)
	return personalMenuWriteResult(result, err)
}

func (r *personalMenuRepository) Delete(ctx context.Context, id int64) error {
	result, err := r.db.ExecContext(ctx, "DELETE FROM personal_menu_items WHERE id=$1", id)
	return personalMenuWriteResult(result, err)
}

func personalMenuWriteResult(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return service.ErrPersonalMenuNotFound
	}
	return nil
}
